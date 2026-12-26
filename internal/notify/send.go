package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"
)

const (
	channelTelegram = "telegram"
	channelWebhook  = "webhook"

	sendTimeout = 10 * time.Second
	queueSize   = 100
)

var channels = []string{channelTelegram, channelWebhook}

// defaultRetryDelays are the pauses before a failed message is sent again.
var defaultRetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// Message is one notification, and the JSON body the webhook receives.
type Message struct {
	Event    string       `json:"event"`
	Text     string       `json:"text"`
	Time     time.Time    `json:"time"`
	Instance *InstanceRef `json:"instance,omitempty"`
	Reason   string       `json:"reason,omitempty"`
	Devices  []DeviceRef  `json:"devices,omitempty"`
}

type InstanceRef struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

type DeviceRef struct {
	ID    string `json:"id"`
	Phone string `json:"phone,omitempty"`
	Name  string `json:"name,omitempty"`
}

// Delivery is the result of sending one message over one channel.
type Delivery struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

// ErrNoChannel is returned by Test when no channel is on.
var ErrNoChannel = errors.New("turn on Telegram or the webhook first")

// Test sends a test message over every enabled channel and waits for the
// results.
func (s *Service) Test(ctx context.Context) (map[string]Delivery, error) {
	settings := s.current()
	if !settings.anyChannel() {
		return nil, ErrNoChannel
	}
	message := Message{Event: "test", Text: "✅ Test message from GOWA Manager. Notifications work.", Time: s.now().UTC()}
	results := make(map[string]Delivery)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, channel := range channels {
		if !settings.enabled(channel) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := s.record(channel, s.send(ctx, channel, settings, message))
			mu.Lock()
			defer mu.Unlock()
			results[channel] = result
		}()
	}
	wg.Wait()
	return results, nil
}

// enqueue hands a message to the workers of the enabled channels. It never
// blocks, because callers may be handling an instance's exit.
func (s *Service) enqueue(settings Settings, message Message) {
	message.Time = s.now().UTC()
	for _, channel := range channels {
		if !settings.enabled(channel) {
			continue
		}
		select {
		case s.queues[channel] <- message:
		default:
			s.logger.Warn("notification dropped: too many are waiting", "channel", channel, "event", message.Event)
		}
	}
}

// deliver sends the queued messages of one channel in order until ctx ends.
func (s *Service) deliver(ctx context.Context, channel string) {
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-s.queues[channel]:
			s.deliverOne(ctx, channel, message)
		}
	}
}

func (s *Service) deliverOne(ctx context.Context, channel string, message Message) {
	for attempt := 0; ; attempt++ {
		settings := s.current()
		if !settings.enabled(channel) {
			return
		}
		err := s.send(ctx, channel, settings, message)
		if ctx.Err() != nil {
			return
		}
		s.record(channel, err)
		if err == nil {
			return
		}
		var status *statusError
		permanent := errors.As(err, &status) && !status.temporary()
		if permanent || attempt >= len(s.retryDelays) {
			// The error itself may name the webhook's host; it is shown to
			// the admin on the settings page instead.
			s.logger.Warn("notification could not be sent", "channel", channel, "event", message.Event, "attempts", attempt+1)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.retryDelays[attempt]):
		}
	}
}

func (s *Service) record(channel string, err error) Delivery {
	delivery := Delivery{At: s.now().UTC(), OK: err == nil}
	if err != nil {
		delivery.Error = err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last[channel] = delivery
	return delivery
}

// statusError is an answer other than 2xx.
type statusError struct {
	code   int
	detail string
}

func (e *statusError) Error() string {
	switch {
	case e.detail != "":
		return fmt.Sprintf("status %d: %s", e.code, e.detail)
	case e.code >= 300 && e.code < 400:
		return fmt.Sprintf("status %d: the URL redirects; use the final address", e.code)
	}
	return fmt.Sprintf("status %d", e.code)
}

func (e *statusError) temporary() bool {
	return e.code >= 500 || e.code == http.StatusTooManyRequests || e.code == http.StatusRequestTimeout
}

// send makes one attempt. Its errors contain neither the bot token nor the
// webhook URL.
func (s *Service) send(ctx context.Context, channel string, settings Settings, message Message) error {
	target, body := settings.Webhook.URL, any(message)
	if channel == channelTelegram {
		target = s.telegramURL + "/bot" + settings.Telegram.BotToken + "/sendMessage"
		text := message.Text
		if message.Reason != "" {
			text += "\n\nReason: " + message.Reason
		}
		body = map[string]any{"chat_id": settings.Telegram.ChatID, "text": text, "disable_web_page_preview": true}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return errors.New("the address is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "gowa-manager")
	resp, err := s.client.Do(req)
	if err != nil {
		return transportError(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	status := &statusError{code: resp.StatusCode}
	if channel == channelTelegram {
		var telegram struct {
			Description string `json:"description"`
		}
		_ = json.Unmarshal(answer, &telegram)
		status.detail = telegram.Description
	}
	return status
}

// transportError describes why there was no answer. The text of err is not
// used: it can include the URL, or a secret address the server redirects to.
func transportError(err error) error {
	var (
		timeout     net.Error
		dns         *net.DNSError
		certificate *tls.CertificateVerificationError
		errno       syscall.Errno
	)
	switch {
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("no answer in time")
	case errors.As(err, &dns):
		return errors.New("the host name could not be found")
	case errors.As(err, &certificate):
		return errors.New("the server's TLS certificate is not valid")
	case errors.Is(err, http.ErrSchemeMismatch):
		return errors.New("the server does not use HTTPS")
	case errors.As(err, &errno):
		return fmt.Errorf("the connection failed: %s", errno.Error())
	}
	return errors.New("the server sent no valid answer")
}
