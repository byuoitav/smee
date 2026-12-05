package streamwrapper

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/byuoitav/smee/internal/smee"
	"go.uber.org/zap"
)

type StreamWrapper struct {
	EventStreamer smee.EventStreamer
	Log           *zap.Logger

	once      sync.Once
	mu        sync.Mutex
	streaming bool
	streams   map[*wrappedStream]struct{}
}

type wrappedStream struct {
	wrapper *StreamWrapper
	events  chan smee.Event
}

func (s *StreamWrapper) Stream(ctx context.Context) (smee.EventStream, error) {
	s.once.Do(func() {
		s.streams = make(map[*wrappedStream]struct{})
	})

	s.mu.Lock()
	defer s.mu.Unlock()

	wrapped := &wrappedStream{
		wrapper: s,
		// this channel is buffered to make it less likely for
		// events to be missed if a receiver is busy
		events: make(chan smee.Event, 512),
	}
	s.streams[wrapped] = struct{}{}

	if !s.streaming {
		// create a new base stream
		if s.Log != nil {
			s.Log.Debug("Opening shared event stream")
		}
		stream, err := s.EventStreamer.Stream(ctx)
		if err != nil {
			delete(s.streams, wrapped)
			close(wrapped.events)
			if s.Log != nil {
				s.Log.Debug("Unable to open shared event stream", zap.Error(err))
			}
			return nil, fmt.Errorf("unable to create base stream: %w", err)
		}

		go s.startStream(stream)
		s.streaming = true
	} else if s.Log != nil {
		s.Log.Debug("Attached consumer to shared event stream", zap.Int("consumerCount", len(s.streams)))
	}

	return wrapped, nil
}

func (s *StreamWrapper) startStream(stream smee.EventStream) {
	var outageStarted time.Time
	var outageReported bool
	markOutage := func(err error, message string) {
		if outageReported {
			return
		}
		outageStarted = time.Now()
		outageReported = true
		if s.Log != nil {
			s.Log.Warn(message, zap.Error(err))
		}
	}
	markRecovered := func() {
		if !outageReported {
			return
		}
		if s.Log != nil {
			s.Log.Info("Shared event stream recovered", zap.Duration("outageDuration", time.Since(outageStarted)))
		}
		outageReported = false
	}

	defer func() {
		s.mu.Lock()
		if len(s.streams) > 0 {
			// A subscriber may have arrived while this pump was shutting down.
			// Keep the wrapper alive and let the new pump retry stream setup.
			s.streaming = true
			go s.startStream(nil)
		} else {
			s.streaming = false
		}
		s.mu.Unlock()
	}()

	distribute := func(event smee.Event) bool {
		s.mu.Lock()
		defer s.mu.Unlock()

		for wrapped := range s.streams {
			select {
			case wrapped.events <- event:
			default:
			}
		}

		return len(s.streams) == 0
	}

	for {
		if stream == nil {
			var err error
			stream, err = s.EventStreamer.Stream(context.Background())
			if err != nil {
				markOutage(err, "Unable to reconnect shared event stream")
				if !s.waitBeforeRetry() {
					return
				}
				continue
			}
		}

		nextCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		event, err := stream.Next(nextCtx)
		cancel()
		if err == nil {
			markRecovered()
			if done := distribute(event); done {
				_ = stream.Close()
				return
			}
			continue
		}

		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			markOutage(err, "Shared event stream read failed; reconnecting")
		}
		_ = stream.Close()
		stream = nil
		if done := s.noSubscribers(); done {
			return
		}
		if !s.waitBeforeRetry() {
			return
		}
	}
}

func (s *StreamWrapper) noSubscribers() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams) == 0
}

func (s *StreamWrapper) waitBeforeRetry() bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	<-timer.C
	return !s.noSubscribers()
}

func (s *wrappedStream) Next(ctx context.Context) (smee.Event, error) {
	select {
	case event, ok := <-s.events:
		if !ok {
			return smee.Event{}, errors.New("stream closed")
		}

		return event, nil
	case <-ctx.Done():
		return smee.Event{}, ctx.Err()
	}
}

func (s *wrappedStream) Close() error {
	s.wrapper.mu.Lock()
	defer s.wrapper.mu.Unlock()
	delete(s.wrapper.streams, s)
	close(s.events)
	return nil
}
