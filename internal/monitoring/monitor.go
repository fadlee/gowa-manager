package monitoring

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

var ErrProcessNotFound = errors.New("process not found")

type Sample struct {
	CPUPercent    float64
	MemoryMB      float64
	MemoryPercent float64
	At            time.Time
}

type ProcessSample struct {
	PID int
	// CPUPercent is the CPU usage averaged over the process lifetime. It is
	// only used until a second sample allows a delta over CPUSeconds.
	CPUPercent float64
	// CPUSeconds is the cumulative user+system CPU time. HasCPUTime reports
	// whether the sampler filled it in.
	CPUSeconds    float64
	HasCPUTime    bool
	MemoryMB      float64
	MemoryPercent float64
	Children      []int
}

type Resources struct {
	CPUPercent    float64  `json:"cpuPercent"`
	MemoryMB      float64  `json:"memoryMB"`
	MemoryPercent float64  `json:"memoryPercent"`
	AvgCPU        *float64 `json:"avgCpu,omitempty"`
	AvgMemory     *float64 `json:"avgMemory,omitempty"`
	DiskMB        *float64 `json:"diskMB,omitempty"`
}

type Sampler interface {
	Process(context.Context, int) (ProcessSample, error)
	DiskUsageMB(context.Context, string) (float64, error)
}

type MonitorOptions struct {
	Sampler      Sampler
	HistoryLimit int
	DiskCacheTTL time.Duration
	Now          func() time.Time
}

type Monitor struct {
	sampler Sampler
	history *History
	ttl     time.Duration
	now     func() time.Time

	mu    sync.Mutex
	disks map[int64]*diskEntry
	cpu   map[int]cpuMark

	diskWalks chan struct{} // limits concurrent directory walks
}

// cpuMark is the CPU-time baseline of one PID, used to turn cumulative CPU
// time into current usage between two samples.
type cpuMark struct {
	seconds float64
	at      time.Time
	percent float64
}

// minCPUWindow is the shortest wall-clock window used for a CPU delta. A
// caller that samples sooner (such as a UI poll right after the analytics
// collector) gets the last computed value instead of a noisy one.
const minCPUWindow = time.Second

// staleCPUMark drops baselines of PIDs that have not been sampled for a while.
const staleCPUMark = time.Hour

// diskEntry is the last known disk usage of one instance. The directory walk
// that measures it can take much longer than a status request may wait, so it
// runs in the background and requests get the last value meanwhile.
type diskEntry struct {
	value  float64
	known  bool
	nextAt time.Time     // no new walk before this time
	walk   chan struct{} // closed when the running walk ends; nil when idle
	cancel context.CancelFunc
}

const (
	maxDiskWalks = 4
	// diskWalkTimeout gives up on a directory that cannot be read through,
	// such as one on a network drive that went away.
	diskWalkTimeout = 10 * time.Minute
	// diskWalkRest is the pause after a walk, as a multiple of the time it
	// took. It keeps large directories from being walked all the time.
	diskWalkRest = 10
)

func New(opts MonitorOptions) *Monitor {
	sampler := opts.Sampler
	if sampler == nil {
		sampler = GopsutilSampler{}
	}
	ttl := opts.DiskCacheTTL
	if ttl <= 0 {
		// Large directories are measured less often; see diskWalkRest.
		ttl = 5 * time.Second
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Monitor{sampler: sampler, history: NewHistory(opts.HistoryLimit), ttl: ttl, now: now, disks: map[int64]*diskEntry{}, cpu: map[int]cpuMark{}, diskWalks: make(chan struct{}, maxDiskWalks)}
}

func (m *Monitor) Resources(ctx context.Context, instanceID int64, pid int, dataDir string) (Resources, bool) {
	if pid <= 0 {
		return Resources{}, false
	}
	agg, err := m.processTree(ctx, pid, map[int]bool{})
	if err != nil {
		return Resources{}, false
	}
	m.pruneCPUMarks()
	sample := Sample{CPUPercent: agg.CPUPercent, MemoryMB: agg.MemoryMB, MemoryPercent: agg.MemoryPercent, At: m.now()}
	m.history.Record(instanceID, sample)
	avg := m.history.Average(instanceID)
	res := Resources{CPUPercent: sample.CPUPercent, MemoryMB: sample.MemoryMB, MemoryPercent: sample.MemoryPercent, AvgCPU: &avg.AvgCPU, AvgMemory: &avg.AvgMemory}
	res.DiskMB = m.disk(ctx, instanceID, dataDir)
	return res, true
}

func (m *Monitor) History(instanceID int64) []Sample { return m.history.Points(instanceID) }

func (m *Monitor) Clear(instanceID int64) {
	m.history.Clear(instanceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.disks[instanceID]; entry != nil && entry.cancel != nil {
		entry.cancel()
	}
	delete(m.disks, instanceID)
}

func (m *Monitor) processTree(ctx context.Context, pid int, seen map[int]bool) (ProcessSample, error) {
	if seen[pid] {
		return ProcessSample{}, nil
	}
	seen[pid] = true
	root, err := m.sampler.Process(ctx, pid)
	if err != nil {
		return ProcessSample{}, err
	}
	root.CPUPercent = m.currentCPU(root)
	for _, childPID := range root.Children {
		child, err := m.processTree(ctx, childPID, seen)
		if err != nil {
			if errors.Is(err, ErrProcessNotFound) {
				continue
			}
			return ProcessSample{}, err
		}
		root.CPUPercent += child.CPUPercent
		root.MemoryMB += child.MemoryMB
		root.MemoryPercent += child.MemoryPercent
	}
	return root, nil
}

// currentCPU returns the CPU usage of one process since its previous sample.
// Without a usable previous sample it falls back to the lifetime average.
func (m *Monitor) currentCPU(sample ProcessSample) float64 {
	if !sample.HasCPUTime {
		return sample.CPUPercent
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	prev, ok := m.cpu[sample.PID]
	if ok && sample.CPUSeconds >= prev.seconds {
		elapsed := now.Sub(prev.at)
		if elapsed < minCPUWindow {
			return prev.percent
		}
		percent := (sample.CPUSeconds - prev.seconds) / elapsed.Seconds() * 100
		m.cpu[sample.PID] = cpuMark{seconds: sample.CPUSeconds, at: now, percent: percent}
		return percent
	}
	// First sample, or the PID was reused by a new process.
	m.cpu[sample.PID] = cpuMark{seconds: sample.CPUSeconds, at: now, percent: sample.CPUPercent}
	return sample.CPUPercent
}

func (m *Monitor) pruneCPUMarks() {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for pid, mark := range m.cpu {
		if now.Sub(mark.at) > staleCPUMark {
			delete(m.cpu, pid)
		}
	}
}

// disk returns the last known disk usage of an instance and starts a new walk
// when that value is due for a refresh. Only while nothing is known yet does
// it wait for the walk, at most until ctx is done.
func (m *Monitor) disk(ctx context.Context, instanceID int64, dataDir string) *float64 {
	if dataDir == "" {
		return nil
	}
	m.mu.Lock()
	entry := m.disks[instanceID]
	if entry == nil {
		entry = &diskEntry{}
		m.disks[instanceID] = entry
	}
	if entry.walk == nil && !m.now().Before(entry.nextAt) {
		walkCtx, cancel := context.WithCancel(context.Background())
		entry.walk, entry.cancel = make(chan struct{}), cancel
		go m.walkDisk(walkCtx, entry, dataDir)
	}
	known, value, walk := entry.known, entry.value, entry.walk
	m.mu.Unlock()
	if known {
		return &value
	}
	if walk == nil {
		return nil
	}
	select {
	case <-walk:
	case <-ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !entry.known {
		return nil
	}
	value = entry.value
	return &value
}

// walkDisk measures dataDir and stores the result in entry. After Clear the
// entry is no longer in use, so a late result changes nothing.
func (m *Monitor) walkDisk(ctx context.Context, entry *diskEntry, dataDir string) {
	var value float64
	var took time.Duration
	var err error
	select {
	case m.diskWalks <- struct{}{}:
		walkCtx, cancel := context.WithTimeout(ctx, diskWalkTimeout)
		start := m.now()
		value, err = m.sampler.DiskUsageMB(walkCtx, dataDir)
		took = m.now().Sub(start)
		cancel()
		<-m.diskWalks
	case <-ctx.Done():
		err = ctx.Err()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	rest := took * diskWalkRest
	if err == nil {
		entry.value, entry.known = value, true
		rest = max(rest, m.ttl)
	}
	entry.nextAt = m.now().Add(rest)
	entry.cancel()
	close(entry.walk)
	entry.walk, entry.cancel = nil, nil
}

type GopsutilSampler struct{}

func (GopsutilSampler) Process(ctx context.Context, pid int) (ProcessSample, error) {
	p, err := process.NewProcessWithContext(ctx, int32(pid))
	if err != nil {
		return ProcessSample{}, ErrProcessNotFound
	}
	cpu, err := p.CPUPercentWithContext(ctx)
	if err != nil {
		return ProcessSample{}, ErrProcessNotFound
	}
	times, err := p.TimesWithContext(ctx)
	if err != nil {
		return ProcessSample{}, ErrProcessNotFound
	}
	memInfo, err := p.MemoryInfoWithContext(ctx)
	if err != nil {
		return ProcessSample{}, ErrProcessNotFound
	}
	memPercent, err := p.MemoryPercentWithContext(ctx)
	if err != nil {
		return ProcessSample{}, ErrProcessNotFound
	}
	children, err := p.ChildrenWithContext(ctx)
	if err != nil {
		children = nil
	}
	childPIDs := make([]int, 0, len(children))
	for _, child := range children {
		childPIDs = append(childPIDs, int(child.Pid))
	}
	return ProcessSample{PID: pid, CPUPercent: cpu, CPUSeconds: times.User + times.System, HasCPUTime: true, MemoryMB: float64(memInfo.RSS) / 1024 / 1024, MemoryPercent: float64(memPercent), Children: childPIDs}, nil
}

func (GopsutilSampler) DiskUsageMB(ctx context.Context, dir string) (float64, error) {
	var total uint64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != dir && errors.Is(err, fs.ErrNotExist) {
				return nil // deleted during the walk
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		total += uint64(info.Size())
		return nil
	})
	if err != nil {
		return 0, err
	}
	return float64(total) / 1024 / 1024, nil
}
