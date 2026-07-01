package protocol

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

var (
	ErrTimeout       = errors.New("timeout")
	ErrDisconnected  = errors.New("transport disconnected")
	ErrUnexpectedCmd = errors.New("unexpected command")
)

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
//   SET_INPUT;
//   DPRINT("wait_before_read()\n");
//   if (client) {
//     /* we must put the STROBE low to allow server to send us data */
//     STROBE_LOW;
//   }
//   while (IS_READY) {
//     if (stop_waiting()) errexit(...);
//   }
//   DPRINT("STROBE and BUSY are both LOW now\n");
//   // then the read_xxx()
//
// USB emulation (parcp-usb.c + parcplow.c client path):
//   The signals are set via feature reports (SetModeInput, SetStrobeLow).
//   IS_READY is emulated by GetBusy().
//   We must do the equivalent of the while(IS_READY) busy-wait by polling
//   until !GetBusy().
func (p *PacketConn) waitBeforeRead() error {
	if s, ok := p.T.(TransportSetup); ok {
		s.SetModeInput()
		s.SetStrobeLow()
	}
	// while (IS_READY) { ... }
	for {
		if g, ok := p.T.(interface{ GetBusy() bool }); ok {
			if !g.GetBusy() {
				// STROBE and BUSY are both LOW now
				return nil
			}
		} else {
			// fallback for non-busy-query transport
			time.Sleep(100 * time.Microsecond)
			return nil
		}
		time.Sleep(100 * time.Microsecond)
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

func (p *PacketConn) SendBlockWithOffset(data []byte, offset int64) error {
	var hdr [4]byte
	hdr[0] = 0x08
	hdr[1] = byte(offset >> 16)
	hdr[2] = byte(offset >> 8)
	hdr[3] = byte(offset)
	n := len(data)
	if n > USB_BLOCK_SIZE {
		n = USB_BLOCK_SIZE
	}
	buf := make([]byte, 4+n)
	buf[0] = 0x08
	buf[1] = byte(offset >> 16)
	buf[2] = byte(offset >> 8)
	buf[3] = byte(offset)
	copy(buf[4:], data[:n])
	_, err := p.T.Write(buf)
	return err
}

func (p *PacketConn) RecvBlockWithOffset(data []byte, offset int64) (int, error) {
	var hdr [4]byte
	_, err := io.ReadFull(p.T, hdr[:])
	if err != nil {
		return 0, err
	}
	n := int(hdr[0])
	buf := make([]byte, n)
	_, err = io.ReadFull(p.T, buf)
	if err != nil {
		return 0, err
	}
	recvOff := (int64(hdr[1]) << 16) | (int64(hdr[2]) << 8) | int64(hdr[3])
	if recvOff != offset {
		return 0, fmt.Errorf("offset mismatch: expected %d, got %d", offset, recvOff)
	}
	copy(data[:n], buf)
	return n, nil
}
