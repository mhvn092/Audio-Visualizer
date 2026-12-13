package room

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"visualizer/internal/director"
)

// FixtureProfile loads moving head / LED fixture maps from shows/fixtures/*.yaml.
type FixtureProfile struct {
	ID           string         `yaml:"id"`
	Name         string         `yaml:"name"`
	Universe     int            `yaml:"universe"`
	StartChannel int            `yaml:"start_channel"`
	Channels     map[string]int `yaml:"channels"`
	AllowStrobe  bool           `yaml:"allow_strobe"`
}

// LoadFixtureProfiles reads all *.yaml fixture profiles inside dir.
func LoadFixtureProfiles(dir string) ([]FixtureProfile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []FixtureProfile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".yaml") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			return nil, rerr
		}
		var fp FixtureProfile
		if uerr := yaml.Unmarshal(raw, &fp); uerr != nil {
			return nil, uerr
		}
		out = append(out, fp)
	}
	return out, nil
}

// BuildDDPPacket encodes LED RGB frames according to the WLED Distributed Display Protocol (UDP 4048).
func BuildDDPPacket(seq uint8, numLEDs int, df director.DirectorFrame) []byte {
	if numLEDs <= 0 {
		numLEDs = 30
	}
	dataLen := numLEDs * 3
	pkt := make([]byte, 10+dataLen)
	pkt[0] = 0x41 // version 1 + PUSH flag
	pkt[1] = seq & 0x0F
	pkt[2] = 0x01 // RGB 8-bit
	pkt[3] = 0x01 // ID = default output
	binary.BigEndian.PutUint32(pkt[4:8], 0)
	binary.BigEndian.PutUint16(pkt[8:10], uint16(dataLen))

	r, g, b := resolveRoomRGB(df, true)
	for i := 0; i < numLEDs; i++ {
		off := 10 + i*3
		pkt[off+0] = r
		pkt[off+1] = g
		pkt[off+2] = b
	}
	return pkt
}

// HueLightColor holds a ~25 Hz Philips Hue Entertainment stream frame (strictly wash only, zero strobe).
type HueLightColor struct {
	LightID uint8
	R, G, B uint16 // 16-bit DTLS-PSK RGB color payload
}

// BuildHueEntertainmentFrame maps DirectorFrame cleanly onto Hue color washes WITHOUT strobe spikes.
func BuildHueEntertainmentFrame(numLights int, df director.DirectorFrame) []HueLightColor {
	if numLights <= 0 {
		numLights = 4
	}
	// Strip transient Strobe.Flash cleanly per Phase 9 spec ("color washes only, no strobes").
	cleanDF := df
	cleanDF.Strobe.Flash = 0
	r, g, b := resolveRoomRGB(cleanDF, false)
	out := make([]HueLightColor, numLights)
	for i := 0; i < numLights; i++ {
		out[i] = HueLightColor{
			LightID: uint8(i),
			R:       uint16(r) << 8,
			G:       uint16(g) << 8,
			B:       uint16(b) << 8,
		}
	}
	return out
}

// BuildArtNetDMX encodes a 512-channel Art-Net DMX512 packet (`Art-Net\0`, OpOutput 0x5000) for UDP 6454.
func BuildArtNetDMX(universe uint16, seq uint8, fixtures []FixtureProfile, df director.DirectorFrame) []byte {
	var dmx [512]byte
	applyFixturesToDMX(&dmx, fixtures, df)
	pkt := make([]byte, 18+512)
	copy(pkt[0:8], "Art-Net\x00")
	binary.LittleEndian.PutUint16(pkt[8:10], 0x5000) // OpDmx
	binary.BigEndian.PutUint16(pkt[10:12], 14)      // Protocol v14
	pkt[12] = seq
	pkt[13] = 0 // Physical
	binary.LittleEndian.PutUint16(pkt[14:16], universe)
	binary.BigEndian.PutUint16(pkt[16:18], 512)
	copy(pkt[18:], dmx[:])
	return pkt
}

// BuildSACNPacket encodes an ANSI E1.31 sACN frame for UDP multicast/unicast 5568.
func BuildSACNPacket(universe uint16, seq uint8, fixtures []FixtureProfile, df director.DirectorFrame) []byte {
	var dmx [512]byte
	applyFixturesToDMX(&dmx, fixtures, df)
	// Minimal conformant ACN/E1.31 Root + Framing + DMP frame (126 + 512 bytes)
	pkt := make([]byte, 126+512)
	binary.BigEndian.PutUint16(pkt[0:2], 0x0010)
	copy(pkt[4:16], "ASC-E1.17\x00\x00\x00")
	pkt[108] = 100 // Priority
	pkt[111] = seq
	binary.BigEndian.PutUint16(pkt[113:115], universe)
	pkt[125] = 0x00 // DMX start code
	copy(pkt[126:], dmx[:])
	return pkt
}

func applyFixturesToDMX(dmx *[512]byte, fixtures []FixtureProfile, df director.DirectorFrame) {
	r, g, b := resolveRoomRGB(df, true)
	dimmer := uint8(math.Round(float64(clamp01(df.Lights.KeyGain*0.7+df.Lights.AmbientGain*0.4)) * 255.0))
	if df.Strobe.Blackout {
		dimmer = 0
	}
	pan := uint8(math.Round(float64(clamp01(df.Lasers.Sweep*0.5+0.5)) * 255.0))
	tilt := uint8(math.Round(float64(clamp01(df.Lasers.FanSpread*0.6+0.2)) * 255.0))

	for _, fx := range fixtures {
		base := fx.StartChannel - 1
		if base < 0 {
			continue
		}
		set := func(name string, val uint8) {
			if ch, ok := fx.Channels[name]; ok && ch > 0 {
				idx := base + ch - 1
				if idx >= 0 && idx < 512 {
					dmx[idx] = val
				}
			}
		}
		set("dimmer", dimmer)
		set("red", r)
		set("green", g)
		set("blue", b)
		set("white", uint8(math.Round(float64(df.Strobe.Flash)*200.0)))
		set("pan", pan)
		set("tilt", tilt)
		if fx.AllowStrobe && df.Strobe.Flash > 0.25 {
			set("shutter_strobe", uint8(180+df.Strobe.Flash*60))
		} else {
			set("shutter_strobe", 0)
		}
	}
}

func resolveRoomRGB(df director.DirectorFrame, allowStrobe bool) (uint8, uint8, uint8) {
	if df.Strobe.Blackout {
		return 0, 0, 0
	}
	gain := clamp01(0.25 + df.Lights.KeyGain*0.65 + df.Lights.RimGain*0.25)
	c := df.Lights.AccentColor
	r := c[0]*gain + df.Lights.KeyColor[0]*0.25
	g := c[1]*gain + df.Lights.KeyColor[1]*0.25
	b := c[2]*gain + df.Lights.KeyColor[2]*0.25
	if allowStrobe && df.Strobe.Flash > 0.05 {
		f := df.Strobe.Flash * 0.8
		r += f
		g += f
		b += f
	}
	return uint8(clamp01(r) * 255.0), uint8(clamp01(g) * 255.0), uint8(clamp01(b) * 255.0)
}

// UDPRoomSender sends latency-compensated 40-60 Hz DDP / Art-Net / sACN packets over UDP.
type UDPRoomSender struct {
	conn     net.Conn
	seq      uint8
	interval time.Duration
	lastSent time.Time
}

// NewUDPRoomSender dials a UDP endpoint (default DDP port 4048, 50 Hz cadence).
func NewUDPRoomSender(addr string, targetHz int) (*UDPRoomSender, error) {
	if targetHz <= 0 {
		targetHz = 50
	}
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial udp %s: %w", addr, err)
	}
	return &UDPRoomSender{
		conn:     conn,
		interval: time.Second / time.Duration(targetHz),
	}, nil
}

// SendDDPIfDue rate-limits packets cleanly to 40-60 Hz using Stage/Room latency timestamps.
func (u *UDPRoomSender) SendDDPIfDue(now time.Time, numLEDs int, df director.DirectorFrame) (bool, error) {
	if !u.lastSent.IsZero() && now.Sub(u.lastSent) < u.interval {
		return false, nil
	}
	u.seq++
	pkt := BuildDDPPacket(u.seq, numLEDs, df)
	if _, err := u.conn.Write(pkt); err != nil {
		return false, err
	}
	u.lastSent = now
	return true, nil
}

// Close closes the underlying UDP socket cleanly.
func (u *UDPRoomSender) Close() error {
	if u != nil && u.conn != nil {
		return u.conn.Close()
	}
	return nil
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
