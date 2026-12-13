package sctp

import (
	"fmt"
	"net"
	"syscall"
	"time"
)

type busy struct{}

func (busy) Error() string {
	return syscall.EAGAIN.Error()
}
func (busy) Timeout() bool {
	return true
}
func (busy) Temporary() bool {
	return true
}

// SCTPConn is an implementation of the Conn interface for SCTP network connections.
type SCTPConn struct {
	sock      int
	wDeadline chan (time.Time)
	rDeadline chan (time.Time)
	wPoll     chan any
	rPoll     chan any
}

// Dialer make one-to-many SCTP connection
type Dialer struct {
	sock int
}

// NewDialer bind local interface for SCTP connection
func NewDialer(laddr *SCTPAddr) (d *Dialer, e error) {
	d = &Dialer{}
	if laddr == nil || len(laddr.IP) == 0 {
		e = fmt.Errorf("no local address")
	} else if laddr.IP[0].To4() != nil {
		d.sock, e = sockOpenV4(true)
	} else if laddr.IP[0].To16() != nil {
		d.sock, e = sockOpenV6(true)
	} else {
		e = &net.AddrError{Err: "unknown address format", Addr: laddr.String()}
	}

	// bind SCTP connection
	if e != nil {
	} else if e = sctpBindx(d.sock, laddr.rawBytes()); e != nil {
		sockClose(d.sock)
	}

	if e != nil {
		e = &net.OpError{Op: "listen", Net: "sctp", Addr: laddr, Err: e}
	}
	return
}

// Addr return local address
func (d *Dialer) Addr() net.Addr {
	ptr, n, e := sctpGetladdrs(d.sock)
	if e != nil {
		return nil
	}
	defer sctpFreeladdrs(ptr)

	return resolveFromRawAddr(ptr, n)
}

// Dial to new peer and make new SCTP connection
func (d *Dialer) Dial(raddr *SCTPAddr) (c *SCTPConn, e error) {
	c = &SCTPConn{
		wDeadline: make(chan time.Time, 1),
		rDeadline: make(chan time.Time, 1)}
	if raddr == nil {
		e = fmt.Errorf("nil peer address")
	} else if c.sock, e = sctpConnectx(d.sock, raddr.rawBytes()); e != nil {
	} else if e = registerPoll(c); e != nil {
		sockClose(c.sock)
	}

	if e != nil {
		e = &net.OpError{Op: "dial", Net: "sctp", Source: d.Addr(), Addr: raddr, Err: e}
	}
	c.wDeadline <- time.Time{}
	c.rDeadline <- time.Time{}
	return
}

// Close localport of this dialer
func (d *Dialer) Close() (e error) {
	return sockClose(d.sock)
}

// DialSCTP connects from the local address laddr
// to the remote address raddr.
func DialSCTP(laddr, raddr *SCTPAddr) (c *SCTPConn, e error) {
	d, e := NewDialer(laddr)
	if e == nil {
		c, e = d.Dial(raddr)
		if ce := d.Close(); e == nil && ce != nil {
			c.Close()
			e = ce
		}
	}
	return
}

func (c *SCTPConn) Read(b []byte) (n int, e error) {
	if n, e = sctpRecvmsg(c, b); e != nil {
		e = &net.OpError{
			Op: "read", Net: "sctp",
			Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: e}
		n = 0
	}
	return
}

func (c *SCTPConn) Write(b []byte) (n int, e error) {
	buf := make([]byte, len(b))
	copy(buf, b)
	if n, e = sctpSend(c, b); e != nil {
		e = &net.OpError{
			Op: "write", Net: "sctp",
			Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: e}
		n = 0
	}
	return
}

// Close closes the connection.
func (c *SCTPConn) Close() (e error) {
	if e = sockClose(c.sock); e != nil {
		e = &net.OpError{
			Op: "close", Net: "sctp",
			Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: e}
	}
	return e
}

// LocalAddr returns the local network address.
func (c *SCTPConn) LocalAddr() net.Addr {
	ptr, n, e := sctpGetladdrs(c.sock)
	defer sctpFreeladdrs(ptr)
	if e != nil {
		return nil
	}
	return resolveFromRawAddr(ptr, n)
}

// RemoteAddr returns the remote network address.
func (c *SCTPConn) RemoteAddr() net.Addr {
	ptr, n, e := sctpGetpaddrs(c.sock)
	defer sctpFreepaddrs(ptr)
	if e != nil {
		return nil
	}
	return resolveFromRawAddr(ptr, n)
}

// SetDeadline implements the Conn SetDeadline method.
func (c *SCTPConn) SetDeadline(t time.Time) error {
	<-c.rDeadline
	c.rDeadline <- t
	<-c.wDeadline
	c.wDeadline <- t
	return nil
}

// SetReadDeadline implements the Conn SetReadDeadline method.
func (c *SCTPConn) SetReadDeadline(t time.Time) error {
	<-c.rDeadline
	c.rDeadline <- t
	return nil
}

// SetWriteDeadline implements the Conn SetWriteDeadline method.
func (c *SCTPConn) SetWriteDeadline(t time.Time) error {
	<-c.wDeadline
	c.wDeadline <- t
	return nil
}

/*
// SetRtoInfo set retransmit timer options
func (c *SCTPConn) SetRtoInfo(ini, min, max int) error {
	type opt struct {
		assocID assocT
		ini     uint32
		max     uint32
		min     uint32
	}
	attr := opt{
		assocID: c.id,
		ini:     uint32(ini),
		max:     uint32(max),
		min:     uint32(min)}
	l := unsafe.Sizeof(attr)
	p := unsafe.Pointer(&attr)

	return setSockOpt(c.l.sock, sctpRtoInfo, p, l)
}

// SetAssocinfo set association parameter
func (c *SCTPConn) SetAssocinfo(pRwnd, lRwnd, cLife, assocMaxRxt, numPeerDest int) error {
	type opt struct {
		assocID     assocT
		pRwnd       uint32
		lRwnd       uint32
		cLife       uint32
		assocMaxRxt uint16
		numPeerDest uint16
	}
	attr := opt{
		assocID:     c.id,
		pRwnd:       uint32(pRwnd),
		lRwnd:       uint32(lRwnd),
		cLife:       uint32(cLife),
		assocMaxRxt: uint16(assocMaxRxt),
		numPeerDest: uint16(numPeerDest)}
	l := unsafe.Sizeof(attr)
	p := unsafe.Pointer(&attr)

	return setSockOpt(c.l.sock, sctpAssocInfo, p, l)
}

// SetNodelay set delay answer or not
func (c *SCTPConn) SetNodelay(attr bool) error {
	l := unsafe.Sizeof(attr)
	p := unsafe.Pointer(&attr)

	return setSockOpt(c.l.sock, sctpNodelay, p, l)
}

const (
	HB_ENABLE         = uint32(C.SPP_HB_ENABLE)
	HB_DISABLE        = uint32(C.SPP_HB_DISABLE)
	HB_DEMAND         = uint32(C.SPP_HB_DEMAND)
	PMTUD_ENABLE      = uint32(C.SPP_PMTUD_ENABLE)
	PMTUD_DISABLE     = uint32(C.SPP_PMTUD_DISABLE)
	SACKDELAY_ENABLE  = uint32(C.SPP_SACKDELAY_ENABLE)
	SACKDELAY_DISABLE = uint32(C.SPP_SACKDELAY_DISABLE)
	HB_TIME_IS_ZERO   = uint32(C.SPP_HB_TIME_IS_ZERO)
)

func (c *SCTPConn) SetPeerAddrParams(
	hbinterval uint32, pathmaxrxt uint16, pathmtu, sackdelay, flags uint32) error {
	attr := C.struct_sctp_paddrparams{}
	l := C.socklen_t(unsafe.Sizeof(attr))

	attr.spp_assoc_id = c.id
	attr.spp_hbinterval = C.__u32(hbinterval)
	attr.spp_pathmaxrxt = C.__u16(pathmaxrxt)
	//attr.spp_pathmtu = C.__u32(pathmtu)
	//attr.spp_sackdelay = C.__u32(sackdelay)
	//attr.spp_flags = C.__u32(flags)

	p := unsafe.Pointer(&attr)
	i, e := C.setsockopt(c.sock, C.SOL_SCTP, C.SCTP_PEER_ADDR_PARAMS, p, l)
	if int(i) < 0 {
		return e
	}
	return nil
}
*/
