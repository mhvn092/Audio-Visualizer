package frontier

import (
	"encoding/json"
	"net"
	"time"

	"visualizer/internal/director"
)

// StageLinkPacket is a compact wire representation of director.DirectorFrame pushed at 240 Hz
// over local UDP to an optional external live UE5 renderer (`ColossusStage.exe`) on multi-GPU rigs.
type StageLinkPacket struct {
	FrameIndex uint64     `json:"fi"`
	AudioMs    float64    `json:"t_ms"`
	BPM        float32    `json:"bpm"`
	SceneIdx   int        `json:"sc"`
	Intensity  int        `json:"int"`
	FamilyID   string     `json:"fam"`
	CameraPos  [3]float32 `json:"cam_pos"`
	CameraLook [3]float32 `json:"cam_look"`
	FOVDeg     float32    `json:"fov"`
	KeyGain    float32    `json:"key"`
	RimGain    float32    `json:"rim"`
	AccentRGB  [3]float32 `json:"acc"`
	Flash      float32    `json:"flash"`
	Blackout   bool       `json:"blk"`
	HeroState  string     `json:"hero"`
	Dissolve   float32    `json:"dis"`
}

// StageLinkSender transmits 240 Hz DirectorFrames non-blockingly when Switches.EnableStageLinkUE5 is true.
type StageLinkSender struct {
	enabled bool
	conn    net.Conn
	sent    uint64
	dropped uint64
}

// NewStageLinkSender opens a non-blocking UDP bridge to targetAddr (e.g. "127.0.0.1:9750").
func NewStageLinkSender(enabled bool, targetAddr string) (*StageLinkSender, error) {
	if !enabled {
		return &StageLinkSender{enabled: false}, nil
	}
	conn, err := net.Dial("udp", targetAddr)
	if err != nil {
		return &StageLinkSender{enabled: false}, err
	}
	return &StageLinkSender{enabled: true, conn: conn}, nil
}

// SendFrame encodes & sends df non-blockingly; falls back immediately with zero frame stall if disabled/busy.
func (s *StageLinkSender) SendFrame(df director.DirectorFrame) bool {
	if s == nil || !s.enabled || s.conn == nil {
		return false
	}
	pkt := StageLinkPacket{
		FrameIndex: df.FrameIndex,
		AudioMs:    float64(df.AudioTime) / float64(time.Millisecond),
		BPM:        df.Clock.BPM,
		SceneIdx:   df.SceneIndex,
		Intensity:  df.Intensity,
		FamilyID:   df.Look.FamilyID,
		CameraPos:  df.Camera.Pos,
		CameraLook: df.Camera.LookAt,
		FOVDeg:     df.Camera.FOVDeg,
		KeyGain:    df.Lights.KeyGain,
		RimGain:    df.Lights.RimGain,
		AccentRGB:  df.Lights.AccentColor,
		Flash:      df.Strobe.Flash,
		Blackout:   df.Strobe.Blackout,
		HeroState:  df.Hero.State,
		Dissolve:   df.Hero.Dissolve,
	}
	raw, err := json.Marshal(pkt)
	if err != nil {
		s.dropped++
		return false
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(500 * time.Microsecond))
	if _, err := s.conn.Write(raw); err != nil {
		s.dropped++
		return false
	}
	s.sent++
	return true
}

// Close closes the StageLink socket cleanly.
func (s *StageLinkSender) Close() error {
	if s != nil && s.conn != nil {
		return s.conn.Close()
	}
	return nil
}
