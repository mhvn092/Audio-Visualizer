//go:build !legacy

package ebiten

import (
	"context"
	"fmt"

	"visualizer/internal/render"
)

// StubRenderer is returned in default builds where legacy Ebiten is excluded (Task 8).
// Build with `-tags legacy` to enable the Ebiten + Kage backend.
type StubRenderer struct{}

func New() render.Renderer {
	return &StubRenderer{}
}

func (s *StubRenderer) Init(_ render.Config) error {
	return fmt.Errorf("ebiten renderer is disabled in default builds (removed in Phase 1 Task 8); rebuild with `-tags legacy` or use `-renderer=wgpu`")
}

func (s *StubRenderer) Resize(_, _ int) {}

func (s *StubRenderer) Load(_ context.Context, _ render.AssetRef) error { return nil }

func (s *StubRenderer) Prewarm(_ render.WorldID) error { return nil }

func (s *StubRenderer) Draw(_ *render.Frame) (render.Stats, error) {
	return render.Stats{}, nil
}

func (s *StubRenderer) PollInput() render.InputEvents {
	return render.InputEvents{Quit: true}
}

func (s *StubRenderer) SetWindowTitle(_ string) {}

func (s *StubRenderer) ReadbackRGBA() ([]byte, int, int, error) {
	return nil, 0, 0, fmt.Errorf("ebiten stub does not support ReadbackRGBA")
}

func (s *StubRenderer) Close() {}
