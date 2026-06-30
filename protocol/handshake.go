package protocol

import (
	"fmt"
	"log"
	"time"
)

type Side int

const (
	SideClient Side = iota
	SideServer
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
	FileBuffers byte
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

func DefaultParameters() *Parameters {
	return &Parameters{
		Checksum:      true,
		DirbufLines:   256,
		BlockSizeKB:   50,
		FileBuffers:   1,
		OverOlder:     'S',
		OverNewer:     'R',
		SendSubdir:    true,
	}
}

func ClientHandshake(p *PacketConn) error {
	// C client: SET_INPUT; STROBE_HIGH;
	if s, ok := p.T.(TransportSetup); ok {
		s.SetModeInput()
		s.SetStrobeHigh()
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

func ServerHandshake(p *PacketConn) error {
	cmd, err := p.ReadWord()
	if err != nil {
		return fmt.Errorf("read hi: %w", err)
	}
	if cmd != HI_CLIENT {
		return fmt.Errorf("expected HI_CLIENT (0x%04x), got 0x%04x", HI_CLIENT, cmd)
	}
	if err := p.WriteWord(HI_SERVER); err != nil {
		return fmt.Errorf("send hi response: %w", err)
	}
	if err := p.WriteWord(PROTOKOL_VAL); err != nil {
		return fmt.Errorf("send protocol version: %w", err)
	}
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
	if err := p.WriteWord(params.DirbufLines); err != nil {
		return err
	}
	over := uint16(params.OverOlder) | (uint16(params.OverNewer) << 8)
	if err := p.WriteWord(over); err != nil {
		return err
	}
	return nil
}

func ReceiveParameters(p *PacketConn) (*Parameters, error) {
	cmd, err := p.ReadWord()
	if err != nil {
		return nil, err
	}
	if cmd != M_PARS {
		return nil, fmt.Errorf("expected M_PARS, got 0x%04x", cmd)
	}
	params := DefaultParameters()

	flags, err := p.ReadWord()
	if err != nil {
		return nil, err
	}
	params.CaseSensitive = flags&B_CASE != 0
	params.ShowHidden = flags&B_HIDDEN != 0
	params.SendSubdir = flags&B_SUBDIR != 0
	params.KeepTimestamp = flags&B_TIMESTAMP != 0
	params.Checksum = flags&B_CHECKSUM != 0
	params.KeepAttribs = flags&B_ATTRIBS != 0
	params.ArchiveMode = flags&B_ARCH_MODE != 0
	params.PreserveCase = flags&B_PRESERVE != 0
	params.CheckInfo = flags&B_CHECKINFO != 0

	blocksize, err := p.ReadLong()
	if err != nil {
		return nil, err
	}
	params.BlockSizeKB = blocksize / 2

	dirbuf, err := p.ReadWord()
	if err != nil {
		return nil, err
	}
	params.DirbufLines = dirbuf

	over, err := p.ReadWord()
	if err != nil {
		return nil, err
	}
	params.OverOlder = byte(over & 0xff)
	params.OverNewer = byte((over >> 8) & 0xff)

	return params, nil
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

func ExchangeFeaturesServer(p *PacketConn) (uint32, error) {
	// C receive_features(): read_long(client_features) → AND → write_long(result)
	clientFeatures, err := p.ReadLong()
	if err != nil {
		return 0, err
	}
	serverFeatures := uint32(ALL_FEATURES)
	result := clientFeatures & serverFeatures
	if err := p.WriteLong(result); err != nil {
		return 0, err
	}
	return result, nil
}

func HasLongLong(features uint32) bool {
	return features&FEATURE_LONGLONG != 0
}
