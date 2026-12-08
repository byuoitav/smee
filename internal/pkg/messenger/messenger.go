package messenger

import (
	"context"
	"errors"
	"fmt"

	"github.com/byuoitav/central-event-system/hub/base"
	"github.com/byuoitav/central-event-system/messenger"
	"github.com/byuoitav/smee/internal/smee"
)

type Messenger struct {
	HubURL string
}

type stream struct {
	m    *messenger.Messenger
	done chan struct{}
}

func (m *Messenger) Stream(ctx context.Context) (smee.EventStream, error) {
	mess, err := messenger.BuildMessenger(m.HubURL, base.Messenger, 10000)
	if err != nil {
		var buildErr error = err
		return nil, fmt.Errorf("unable to build messenger: %w", buildErr)
	}

	mess.SubscribeToRooms("*")
	return &stream{
		m:    mess,
		done: make(chan struct{}),
	}, nil
}

func (s *stream) Next(ctx context.Context) (smee.Event, error) {
	event := make(chan smee.Event, 1)
	go func() {
		incoming := s.m.ReceiveEvent()
		event <- smee.Event{
			RoomID:   incoming.TargetDevice.RoomID,
			DeviceID: incoming.TargetDevice.DeviceID,
			Key:      incoming.Key,
			Value:    incoming.Value,
		}
	}()

	select {
	case event := <-event:
		return event, nil
	case <-s.done:
		return smee.Event{}, errors.New("stream closed")
	case <-ctx.Done():
		return smee.Event{}, ctx.Err()
	}
}

func (s *stream) Close() error {
	close(s.done)
	return nil
}
