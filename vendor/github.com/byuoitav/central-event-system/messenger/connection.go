package messenger

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/byuoitav/central-event-system/hub/base"
	"github.com/byuoitav/central-event-system/hub/hubconn"
	"github.com/byuoitav/common/log"
	"github.com/byuoitav/common/nerr"
	"github.com/byuoitav/common/v2/events"
	"github.com/fatih/color"
	"github.com/gorilla/websocket"
)

const (
	// Interval to wait between retry attempts
	retryInterval = 3 * time.Second
)

// Messenger is the connection from this receiver to a hub
type Messenger struct {
	HubAddr        string
	ConnectionType string

	subscriptionList    map[string]bool
	subscriptionChannel chan base.SubscriptionChange
	readChannel         chan base.EventWrapper

	conn *websocket.Conn

	readDone  chan bool
	writeDone chan bool
}

// ReceiveEvent requests the next available event from the queue
func (h *Messenger) ReceiveEvent() events.Event {
	var e events.Event
	err := json.Unmarshal(h.Receive().Event, &e)
	if err != nil {
		log.L.Warnf("Invalid event received: %v", err.Error())
		return events.Event{}
	}

	return e
}

// Receive .
func (h *Messenger) Receive() base.EventWrapper {
	return <-h.readChannel
}

// SubscribeToRooms .
func (h *Messenger) SubscribeToRooms(r ...string) {
	if len(r) == 0 {
		return
	}

	for i := range r {
		h.subscriptionList[r[i]] = true
	}

	h.subscriptionChannel <- base.SubscriptionChange{
		Rooms:  r,
		Create: true,
	}

}

// BuildMessenger starts a connection to the hub provided, and then returns the connection (messenger)
func BuildMessenger(HubAddress, connectionType string, bufferSize int) (*Messenger, *nerr.E) {
	if len(HubAddress) == 0 {
		return nil, nerr.Createf("error", "unable to build messenger - invalid hub address '%s'", HubAddress)
	}

	log.L.Infof("starting messenger with %v, connection type %v, buffer size %v", HubAddress, connectionType, bufferSize)
	h := &Messenger{
		HubAddr:             HubAddress,
		ConnectionType:      connectionType,
		subscriptionChannel: make(chan base.SubscriptionChange, 100),
		readChannel:         make(chan base.EventWrapper, bufferSize),
		readDone:            make(chan bool, 1),
		writeDone:           make(chan bool, 1),
		subscriptionList:    map[string]bool{},
	}

	// open connection with router
	err := h.openConnection()
	if err != nil {
		log.L.Warnf("Opening connection to hub failed: %v, retrying...", err.Error())

		h.readDone <- true
		h.writeDone <- true
		go h.retryConnection()

		return h, nerr.Create(fmt.Sprintf("failed to open connection to hub %v. retrying connection...", h.HubAddr), "retrying")
	}

	log.L.Infof(color.HiGreenString("Successfully connected to hub %s. Starting pumps...", h.HubAddr))

	// start read/write pumps
	go h.startReadPump()
	go h.startWritePump()

	return h, nil
}

func (h *Messenger) openConnection() error {
	// open connection to the router
	dialer := &websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}

	conn, _, err := dialer.Dial(fmt.Sprintf("%s/connect/%s", h.HubAddr, h.ConnectionType), nil)
	if err != nil {
		return nerr.Create(fmt.Sprintf("failed opening websocket with %v: %s", h.HubAddr, err), "connection-error")
	}

	h.conn = conn
	return nil
}

func (h *Messenger) retryConnection() {
	// mark the connection as 'down'
	log.L.Infof("[retry] Retrying connection, waiting for read and write pump to close before starting.")
	//wait for read to say i'm done.
	<-h.readDone
	log.L.Infof("[retry] Read pump closed")

	//wait for write to be done.
	<-h.writeDone
	log.L.Infof("[retry] Write pump closed")
	log.L.Infof("[retry] Retrying connection")

	//we retry
	err := h.openConnection()

	for err != nil {
		log.L.Infof("[retry] Retry failed, trying to connect to %s again in %v seconds.", h.HubAddr, retryInterval)
		time.Sleep(retryInterval)
		err = h.openConnection()
	}

	//start the pumps again
	log.L.Infof(color.HiGreenString("[Retry] Retry success. Starting pumps"))

	go h.startReadPump()
	go h.startWritePump()

	//we need to resubscribe
	h.SubscribeToRooms(h.getSubList()...)
}

func (h *Messenger) startReadPump() {
	closed := false
	defer func() {
		h.conn.Close()
		if !closed {
			log.L.Warnf("Connection to hub %v is dying.", h.HubAddr)
			h.readDone <- true

		} else {
			log.L.Infof("Closing messenger read pump")
			h.readDone <- true
		}
	}()

	h.conn.SetPingHandler(
		func(string) error {
			log.L.Infof("[%v] Ping!", h.HubAddr)
			h.conn.SetReadDeadline(time.Now().Add(hubconn.PingWait))
			h.conn.WriteControl(websocket.PongMessage, []byte{}, time.Now().Add(hubconn.WriteWait))

			return nil
		})

	h.conn.SetReadDeadline(time.Now().Add(hubconn.PingWait))

	for {
		select {
		default:
			if closed {
				return
			}
			t, b, err := h.conn.ReadMessage()
			if err != nil {
				if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway) {
					log.L.Errorf("Websocket closing: %v", err)
				}
				var opErr *net.OpError
				if errors.As(err, &opErr) {
					closed = true
					return
				}
				log.L.Errorf("Error: %v", err)
				return
			}

			if t != websocket.BinaryMessage {
				log.L.Warnf("Unknown message type %v", t)
				continue
			}

			//parse out room name
			m, er := base.ParseMessage(b)
			if er != nil {
				log.L.Warnf("Poorly formed message %s: %v", b, er.Error())
				continue
			}

			h.readChannel <- m
		}
	}

}

func (h *Messenger) startWritePump() {
	defer func() {
		h.conn.Close()
		log.L.Warnf("Connection to hub %v is dying. Trying to resurrect.", h.HubAddr)
		h.writeDone <- true

		//try to reconnect
		h.retryConnection()
	}()

	for {
		select {
		case _, ok := <-h.readDone:
			if !ok {
				h.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(hubconn.WriteWait))
				return
			}
			// put it back in
			h.readDone <- true
			return

		case s, ok := <-h.subscriptionChannel:
			if !ok {
				h.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(hubconn.WriteWait))
				return
			}
			b, err := json.Marshal(s)
			if err != nil {
				log.L.Errorf("Couldn't marshal subscription change: %v", err.Error())
				continue
			}
			err = h.conn.WriteMessage(websocket.TextMessage, b)
			if err != nil {
				log.L.Errorf("Problem writing message to socket: %v", err.Error())
				return
			}
		}
	}

}

func (h *Messenger) getSubList() []string {
	toReturn := []string{}
	for k := range h.subscriptionList {
		toReturn = append(toReturn, k)
	}
	return toReturn
}
