package diameter

import (
	"errors"
	"time"
)

// Acceptable Application-ID and commands of the application.
// Empty map indicate that accept any application.
var applications = make(map[uint32]application)

type application struct {
	venID    uint32
	handlers map[uint32]Handler
}

// Handler handles Diameter message.
// Inputs are Retry flag and AVPs of Request. Outputs are Error flag and AVPs of Answer.
type Handler func(bool, []AVP) (bool, []AVP)

// Router select destination peer for specific message.
type Router func(Message) *Connection

// Handle registers Diameter request handler for specified command.
// Input Handler is called when when request is from peer.
// Output Handler is used when send request to peer.
func Handle(code, appID, venID uint32, h Handler, rt Router) Handler {
	if _, ok := applications[appID]; !ok {
		applications[appID] = application{
			venID:    venID,
			handlers: make(map[uint32]Handler)}
	}
	applications[appID].handlers[code] = h

	return func(r bool, avp []AVP) (bool, []AVP) {
		m := Message{
			FlgR: true, FlgP: true, FlgE: false, FlgT: r,
			Code: code, AppID: appID,
			HbHID: nextHbH(), EtEID: nextEtE()}
		m.SetAVP(avp)

		var err error
		if rt == nil {
			err = errors.New("no route found")
		} else if c := rt(m); c == nil {
			err = errors.New("no route found")
		} else if len(c.notify) > int(TransactionWait/busyTO*4/5) {
			return true, makeHandleErrorResult(avp, TooBusy, "congested")
		} else {
			m = c.send(m)
			avp, err = m.GetAVP()
		}

		if err != nil {
			return true, makeHandleErrorResult(avp, UnableToDeliver, err.Error())
		}
		return m.FlgE, avp
	}
}

func makeHandleErrorResult(avp []AVP, result uint32, msg string) []AVP {
	res := make([]AVP, 0, 6)
	for _, a := range avp {
		switch a.Code {
		case 277: // Auth-Session-State
			res = append(res, a)
		case 263: // Session-Id
			res = append(res, a)
		}
	}
	res = append(res, SetResultCode(result))
	res = append(res, SetOriginHost(Host))
	res = append(res, SetOriginRealm(Realm))
	res = append(res, SetErrorMessage(msg))
	return res
}

// DefaultRxHandler for receiving Diameter request message without Handler or ralay application.
var DefaultRxHandler func(Message) Message = func(m Message) Message {
	return m.GenerateAnswerBy(UnableToDeliver)
}

// DefaultTxHandler for sending Diameter request message without Handler or relay application.
func (c *Connection) DefaultTxHandler(m Message) Message {
	if !c.stateIs(open) {
		return m.GenerateAnswerBy(UnableToDeliver)
	}
	if _, ok := c.commonApp[m.AppID]; !ok && len(c.commonApp) != 0 {
		return m.GenerateAnswerBy(UnableToDeliver)
	}

	m.HbHID = nextHbH()
	m.FlgR = true
	m.FlgE = false

	return c.send(m)
}

func (c *Connection) send(m Message) Message {
	if !c.stateIs(open) {
		return m.GenerateAnswerBy(UnableToDeliver)
	}

	ch := make(chan Message, 10)
	c.notify <- eventSndMsg{m, ch, time.Now()}

	t := time.AfterFunc(TransactionWait, func() {
		c.notify <- eventRcvAns{m.GenerateAnswerBy(TooBusy)}
	})
	r, ok := <-ch
	t.Stop()

	if !ok {
		m = m.GenerateAnswerBy(UnableToDeliver)
	} else if m.Code != r.Code || m.AppID != r.AppID || m.EtEID != r.EtEID {
		m = m.GenerateAnswerBy(UnableToDeliver)
	} else {
		m = r
	}
	return m
}
