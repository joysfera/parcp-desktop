package protocol

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"time"
)

var ErrDisconnected = errors.New("transport disconnected")

// ErrNoResponse means that a read failed. The adapter waits 1 second for the
// other side, the Timeout value of PARCP is not used with USB.
var ErrNoResponse = errors.New("USB communication failed or the other side did not respond in time")

// ErrAdapterLost means that the adapter itself does not respond.
var ErrAdapterLost = errors.New("USB communication failed, check that the PARCP-USB adapter is connected")

type Transport interface {
	Write(data []byte) (int, error)
	Read(data []byte) (int, error)
	ReadAll(data []byte) error
	Close() error
}

// TransportSetup is an optional interface for transports that need parallel-port-like setup.
type TransportSetup interface {
	SetModeInput()
	SetStrobeHigh()
	SetStrobeLow()
}

// busySignal is implemented by transports that can tell the state of BUSY.
type busySignal interface {
	GetBusy() (bool, error)
}

// The adapter is given up after this many failures in a row, i.e. after about
// a second. The delay is used only after a failure.
const (
	busyRetries    = 20
	busyRetryDelay = 50 * time.Millisecond
)

type PacketConn struct {
	T        Transport
	Features uint32
	Ctx      context.Context
}

func NewPacketConn(t Transport) *PacketConn {
	return &PacketConn{T: t}
}

func (p *PacketConn) WriteWord(v uint16) error {
	var buf [2]byte
	binary.BigEndian.PutUint16(buf[:], v)
	_, err := p.T.Write(buf[:])
	return err
}

// waitBeforeRead implements the C client's wait_before_read() EXACTLY
// for the configuration: IBM defined, USB defined, __LINUX__ defined,
// client==TRUE (PARCP_SERVER undefined, STANDALONE undefined, etc).
//
// C (parcp.c, wait_before_read):
//
//	SET_INPUT;
//	DPRINT("wait_before_read()\n");
//	if (client) {
//	  /* we must put the STROBE low to allow server to send us data */
//	  STROBE_LOW;
//	}
//	while (IS_READY) {
//	  if (stop_waiting()) errexit(...);
//	}
//	DPRINT("STROBE and BUSY are both LOW now\n");
//	// then the read_xxx()
//
// USB emulation (parcp-usb.c + parcplow.c client path):
//
//	The signals are set via feature reports (SetModeInput, SetStrobeLow).
//	IS_READY is emulated by GetBusy().
//	We must do the equivalent of the while(IS_READY) busy-wait by polling
//	until !GetBusy().
//
// We use runtime.Gosched() (no artificial time delay inside the loop).
//
// The wait has no time limit, the other side may be slow, but it ends when the
// adapter does not respond (e.g. it was unplugged).
func (p *PacketConn) waitBeforeRead() error {
	if s, ok := p.T.(TransportSetup); ok {
		s.SetModeInput()
		s.SetStrobeLow()
	}
	// while (IS_READY) { ... }
	g, ok := p.T.(busySignal)
	if !ok {
		// fallback for non-busy-query transport
		return nil
	}
	failures := 0
	for {
		busy, err := g.GetBusy()
		switch {
		case err != nil:
			if failures++; failures >= busyRetries {
				return fmt.Errorf("%w (%v)", ErrAdapterLost, err)
			}
			time.Sleep(busyRetryDelay)
		case !busy:
			// STROBE and BUSY are both LOW now
			return nil
		default:
			failures = 0
			runtime.Gosched()
		}
	}
}

func (p *PacketConn) ReadWord() (uint16, error) {
	var buf [2]byte
	if err := p.ReadBlock(buf[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(buf[:]), nil
}

func (p *PacketConn) WriteLong(v uint32) error {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], v)
	_, err := p.T.Write(buf[:])
	return err
}

func (p *PacketConn) ReadLong() (uint32, error) {
	var buf [4]byte
	if err := p.ReadBlock(buf[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(buf[:]), nil
}

func (p *PacketConn) WriteLong64(v int64) error {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(v))
	_, err := p.T.Write(buf[:])
	return err
}

func (p *PacketConn) ReadLong64() (int64, error) {
	var buf [8]byte
	if err := p.ReadBlock(buf[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(buf[:])), nil
}

func (p *PacketConn) WriteULong64(v uint64) error {
	return p.WriteLong64(int64(v))
}

func (p *PacketConn) ReadULong64() (uint64, error) {
	v, err := p.ReadLong64()
	if err != nil {
		return 0, err
	}
	return uint64(v), nil
}

// send_string protocol:
//
//	sender: write_word(len) → read_word() → if match: write_block(data)
//	receiver: read_word() → write_word(len) → read_block(data)
func (p *PacketConn) SendString(s string) error {
	length := uint16(len(s) + 1)
	if err := p.WriteWord(length); err != nil {
		return err
	}
	echo, err := p.ReadWord()
	if err != nil {
		return fmt.Errorf("send_string echo: %w", err)
	}
	if echo != length {
		return fmt.Errorf("send_string echo mismatch: sent %d, got %d", length, echo)
	}
	buf := append([]byte(s), 0)
	_, err = p.T.Write(buf)
	return err
}

func (p *PacketConn) ReceiveString() (string, error) {
	length, err := p.ReadWord()
	if err != nil {
		return "", err
	}
	if length == 0 {
		return "", nil
	}
	if length == M_ERR {
		return "", fmt.Errorf("server returned error")
	}
	if err := p.WriteWord(length); err != nil {
		return "", err
	}
	buf := make([]byte, length)
	if err := p.ReadBlock(buf); err != nil {
		return "", err
	}
	if buf[length-1] == 0 {
		return string(buf[:length-1]), nil
	}
	return string(buf), nil
}

func (p *PacketConn) WriteBlock(data []byte) error {
	_, err := p.T.Write(data)
	return err
}

func (p *PacketConn) ReadBlock(data []byte) error {
	return p.T.ReadAll(data)
}
