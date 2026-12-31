package protocol

import (
	"errors"
	"fmt"
	"log"
	"time"
)

type Parameters struct {
	CaseSensitive bool
	ShowHidden    bool
	SendSubdir    bool
	KeepTimestamp bool
	Checksum      bool
	KeepAttribs   bool
	ArchiveMode   bool
	PreserveCase  bool
	CheckInfo     bool

	OverOlder byte // 'S', 'R', 'A'
	OverNewer byte // 'S', 'R', 'A'

	DirbufLines uint16
	BlockSizeKB uint32

	// AskOverwrite decides about files that both sides have if OverOlder or
	// OverNewer is 'A'. It may take any time. Without it such files are skipped.
	AskOverwrite func(OverwriteQuestion) OverwriteAnswer
}

func PackParameters(p *Parameters) uint16 {
	var v uint16
	if p.CaseSensitive {
		v |= B_CASE
	}
	if p.ShowHidden {
		v |= B_HIDDEN
	}
	if p.SendSubdir {
		v |= B_SUBDIR
	}
	if p.KeepTimestamp {
		v |= B_TIMESTAMP
	}
	if p.Checksum {
		v |= B_CHECKSUM
	}
	if p.KeepAttribs {
		v |= B_ATTRIBS
	}
	if p.ArchiveMode {
		v |= B_ARCH_MODE
	}
	if p.PreserveCase {
		v |= B_PRESERVE
	}
	if p.CheckInfo {
		v |= B_CHECKINFO
	}
	return v
}

// ErrServerNotReady means that nobody is waiting for us on the other side.
var ErrServerNotReady = errors.New("server is not ready")

func ClientHandshake(p *PacketConn) error {
	// C client: SET_INPUT; STROBE_HIGH;
	if s, ok := p.T.(TransportSetup); ok {
		s.SetModeInput()
		s.SetStrobeHigh()
	}

	// C client: if (! IS_READY) errexit("Server has NOT been started yet ...")
	// Nothing has been sent at this point.
	if g, ok := p.T.(busySignal); ok {
		if busy, err := g.GetBusy(); err == nil && !busy {
			return ErrServerNotReady
		}
	}

	// C client: usleep(2*WAIT4CLIENT) = 200ms
	time.Sleep(200 * time.Millisecond)

	log.Printf("handshake: writing HI_SERVER (0x%04x)", HI_SERVER)
	if err := p.WriteWord(HI_SERVER); err != nil {
		return fmt.Errorf("send hi: %w", err)
	}
	response, err := p.ReadWord()
	if err != nil {
		return fmt.Errorf("read hi response: %w", err)
	}
	log.Printf("handshake: got response 0x%04x", response)
	if response != HI_CLIENT {
		return fmt.Errorf("unexpected handshake response: expected HI_CLIENT (0x%04x), got 0x%04x", HI_CLIENT, response)
	}
	log.Printf("handshake: writing protocol version")
	if err := p.WriteWord(PROTOKOL_VAL); err != nil {
		return fmt.Errorf("send protocol version: %w", err)
	}
	log.Printf("handshake: reading ACK")
	ack, err := p.ReadWord()
	if err != nil {
		return fmt.Errorf("read ACK: %w", err)
	}
	if ack != M_OK {
		return fmt.Errorf("expected M_OK (0x%04x), got 0x%04x", M_OK, ack)
	}
	log.Printf("handshake complete")
	return nil
}

func SendParameters(p *PacketConn, params *Parameters) error {
	// C order: M_PARS, flags(word), buffer_len(long), dirbuf_lines(word), over(word)
	if err := p.WriteWord(M_PARS); err != nil {
		return err
	}
	if err := p.WriteWord(PackParameters(params)); err != nil {
		return err
	}
	if err := p.WriteLong(params.BlockSizeKB * KILO); err != nil {
		return err
	}
	if err := p.WriteWord(min(params.DirbufLines, MAX_REMOTE_LINES)); err != nil {
		return err
	}
	over := uint16(params.OverOlder) | (uint16(params.OverNewer) << 8)
	if err := p.WriteWord(over); err != nil {
		return err
	}
	return nil
}

func ExchangeFeaturesClient(p *PacketConn) (uint32, error) {
	// C send_features(): write_word(M_EXCHANGE_FEATURES) → write_long(client_features) → read_long(result)
	if err := p.WriteWord(M_EXCHANGE_FEATURES); err != nil {
		return 0, err
	}
	if err := p.WriteLong(ALL_FEATURES); err != nil {
		return 0, err
	}
	result, err := p.ReadLong()
	if err != nil {
		return 0, err
	}
	return result, nil
}

func HasLongLong(features uint32) bool {
	return features&FEATURE_LONGLONG != 0
}
