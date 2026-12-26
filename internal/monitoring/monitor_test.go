package monitoring

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestMonitorSamplesProcessTreeAndHistory(t *testing.T) {
	sampler := &fakeSampler{
		processes: map[int]ProcessSample{
			10: {PID: 10, CPUPercent: 12.5, MemoryMB: 100, MemoryPercent: 10, Children: []int{11, 12}},
			11: {PID: 11, CPUPercent: 2.5, MemoryMB: 50, MemoryPercent: 5},
			12: {PID: 12, CPUPercent: 5, MemoryMB: 25, MemoryPercent: 2},
		},
		diskMB: 321,
	}
	m := New(MonitorOptions{Sampler: sampler, HistoryLimit: 5, DiskCacheTTL: time.Second, Now: func() time.Time { return time.Unix(10, 0) }})

	res, ok := m.Resources(context.Background(), 1, 10, `/tmp/instance-1`)
	if !ok {
		t.Fatal("Resources ok = false, want true")
	}
	if res.CPUPercent != 20 || res.MemoryMB != 175 || res.MemoryPercent != 17 {
		t.Fatalf("resources = %+v, want aggregated cpu 20 memory 175 percent 17", res)
	}
	if res.AvgCPU == nil || *res.AvgCPU != 20 || res.AvgMemory == nil || *res.AvgMemory != 175 {
		t.Fatalf("averages = %+v/%+v, want 20/175", res.AvgCPU, res.AvgMemory)
	}
	if res.DiskMB == nil || *res.DiskMB != 321 {
		t.Fatalf("disk = %+v, want 321", res.DiskMB)
	}
}

func TestMonitorOmitsResourcesForMissingOrExitedPID(t *testing.T) {
	m := New(MonitorOptions{Sampler: &fakeSampler{err: ErrProcessNotFound}, HistoryLimit: 5})
	if _, ok := m.Resources(context.Background(), 1, 99, `x`); ok {
		t.Fatal("Resources ok = true for missing process, want false")
	}
}

func TestMonitorOmitsDiskOnFilesystemErrorAndDoesNotCacheError(t *testing.T) {
	now := time.Unix(10, 0)
	sampler := &fakeSampler{processes: map[int]ProcessSample{10: {PID: 10, CPUPercent: 1, MemoryMB: 2, MemoryPercent: 3}}, diskErr: errors.New("denied")}
	m := New(MonitorOptions{Sampler: sampler, HistoryLimit: 5, DiskCacheTTL: time.Second, Now: func() time.Time { return now }})

	res, ok := m.Resources(context.Background(), 1, 10, `dir`)
	if !ok || res.DiskMB != nil {
		t.Fatalf("Resources = %+v ok %v, want ok with omitted disk", res, ok)
	}
	sampler.diskErr = nil
	sampler.diskMB = 42
	res, ok = m.Resources(context.Background(), 1, 10, `dir`)
	if !ok || res.DiskMB == nil || *res.DiskMB != 42 || sampler.diskCalls != 2 {
		t.Fatalf("retry after error Resources = %+v ok %v diskCalls %d, want disk 42", res, ok, sampler.diskCalls)
	}
}

func TestMonitorCachesSuccessfulZeroDiskUsage(t *testing.T) {
	sampler := &fakeSampler{processes: map[int]ProcessSample{10: {PID: 10, CPUPercent: 1, MemoryMB: 2, MemoryPercent: 3}}, diskMB: 0}
	m := New(MonitorOptions{Sampler: sampler, HistoryLimit: 5, DiskCacheTTL: time.Second})

	res, ok := m.Resources(context.Background(), 1, 10, `dir`)
	if !ok || res.DiskMB == nil || *res.DiskMB != 0 {
		t.Fatalf("Resources = %+v ok %v, want zero disk", res, ok)
	}
	sampler.diskErr = errors.New("transient")
	res, ok = m.Resources(context.Background(), 1, 10, `dir`)
	if !ok || res.DiskMB == nil || *res.DiskMB != 0 || sampler.diskCalls != 1 {
		t.Fatalf("cached zero Resources = %+v ok %v diskCalls %d, want cached zero", res, ok, sampler.diskCalls)
	}
}

func TestMonitorConcurrentRequestsAndClear(t *testing.T) {
	sampler := &fakeSampler{processes: map[int]ProcessSample{10: {PID: 10, CPUPercent: 1, MemoryMB: 2, MemoryPercent: 3}}, diskMB: 4}
	m := New(MonitorOptions{Sampler: sampler, HistoryLimit: 10, DiskCacheTTL: time.Minute})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = m.Resources(context.Background(), 1, 10, `dir`) }()
	}
	wg.Wait()
	if got := len(m.History(1)); got != 10 {
		t.Fatalf("History len = %d, want 10", got)
	}
	m.Clear(1)
	if got := len(m.History(1)); got != 0 {
		t.Fatalf("History len after Clear = %d, want 0", got)
	}
	_, _ = m.Resources(context.Background(), 1, 10, `dir`)
	if sampler.diskCalls < 2 {
		t.Fatalf("disk calls after Clear = %d, want cache cleared and traversed again", sampler.diskCalls)
	}
}

type fakeSampler struct {
	mu        sync.Mutex
	processes map[int]ProcessSample
	err       error
	diskMB    float64
	diskErr   error
	diskCalls int
}

func (f *fakeSampler) Process(_ context.Context, pid int) (ProcessSample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return ProcessSample{}, f.err
	}
	p, ok := f.processes[pid]
	if !ok {
		return ProcessSample{}, ErrProcessNotFound
	}
	return p, nil
}

func (f *fakeSampler) DiskUsageMB(_ context.Context, _ string) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.diskCalls++
	return f.diskMB, f.diskErr
}

func TestMonitorCPUUsesDeltaBetweenSamples(t *testing.T) {
	now := time.Unix(100, 0)
	sampler := &fakeSampler{processes: map[int]ProcessSample{10: {PID: 10, CPUPercent: 7, CPUSeconds: 50, HasCPUTime: true}}}
	m := New(MonitorOptions{Sampler: sampler, Now: func() time.Time { return now }})
	setCPU := func(seconds float64) {
		sampler.mu.Lock()
		p := sampler.processes[10]
		p.CPUSeconds = seconds
		sampler.processes[10] = p
		sampler.mu.Unlock()
	}

	// First sample: no baseline yet, so the lifetime average is used.
	res, _ := m.Resources(context.Background(), 1, 10, "")
	if res.CPUPercent != 7 {
		t.Fatalf("first sample cpu = %v, want lifetime average 7", res.CPUPercent)
	}

	// 10s later the process used 5s of CPU: 50%.
	now = now.Add(10 * time.Second)
	setCPU(55)
	res, _ = m.Resources(context.Background(), 1, 10, "")
	if res.CPUPercent != 50 {
		t.Fatalf("delta cpu = %v, want 50", res.CPUPercent)
	}

	// A sample inside the minimum window reuses the last value.
	now = now.Add(100 * time.Millisecond)
	setCPU(55.1)
	res, _ = m.Resources(context.Background(), 1, 10, "")
	if res.CPUPercent != 50 {
		t.Fatalf("short-window cpu = %v, want previous 50", res.CPUPercent)
	}

	// CPU time going backwards means the PID was reused: start over.
	now = now.Add(10 * time.Second)
	setCPU(1)
	res, _ = m.Resources(context.Background(), 1, 10, "")
	if res.CPUPercent != 7 {
		t.Fatalf("reused pid cpu = %v, want lifetime average 7", res.CPUPercent)
	}
}

// slowDisk is a sampler whose directory walks wait for a value to be sent.
type slowDisk struct {
	fakeSampler
	walks    chan struct{}
	results  chan float64
	canceled chan struct{}
}

func (s *slowDisk) DiskUsageMB(ctx context.Context, _ string) (float64, error) {
	s.walks <- struct{}{}
	select {
	case v := <-s.results:
		return v, nil
	case <-ctx.Done():
		s.canceled <- struct{}{}
		return 0, ctx.Err()
	}
}

func TestMonitorMeasuresLargeDirectoriesInTheBackground(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(10, 0)
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	sampler := &slowDisk{
		fakeSampler: fakeSampler{processes: map[int]ProcessSample{10: {PID: 10}}},
		walks:       make(chan struct{}, 10), results: make(chan float64), canceled: make(chan struct{}, 10),
	}
	m := New(MonitorOptions{Sampler: sampler, DiskCacheTTL: 5 * time.Second, Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }})
	poll := func() *float64 {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		res, ok := m.Resources(ctx, 1, 10, "dir")
		if !ok {
			t.Fatal("Resources ok = false")
		}
		return res.DiskMB
	}
	waitFor := func(want float64) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			if got := poll(); got != nil && *got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("disk usage never became %v", want)
			}
		}
	}

	// The walk outlives the requests, and they share it.
	if poll() != nil || poll() != nil {
		t.Fatal("disk usage reported before the walk ended")
	}
	<-sampler.walks
	advance(30 * time.Second)
	sampler.results <- 100
	waitFor(100)

	// It took 30s, so the next walk starts 300s later, not after 5s.
	advance(299 * time.Second)
	poll()
	if len(sampler.walks) != 0 {
		t.Fatal("a slow directory was walked again too early")
	}
	advance(time.Second)
	if got := poll(); got == nil || *got != 100 {
		t.Fatalf("disk usage during a refresh = %v, want the last value", got)
	}
	<-sampler.walks
	sampler.results <- 200
	waitFor(200)

	// Clear stops a running walk and forgets the value.
	advance(time.Hour)
	poll()
	<-sampler.walks
	m.Clear(1)
	select {
	case <-sampler.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("Clear did not stop the walk")
	}
	if got := poll(); got != nil {
		t.Fatalf("disk usage after Clear = %v, want none", *got)
	}
	m.Clear(1)
}
