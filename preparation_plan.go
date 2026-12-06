package fontfind

import (
	"context"
	"encoding/hex"
	"fmt"
	"math"
)

// PreparationPlan identifies a concrete face and complete axis tuple in inspected
// source bytes. It is a plan, not prepared output or permission to run a helper.
// SourceDigest binds it to the inspected content; a later Prepare rejects changes.
type PreparationPlan struct {
	FaceIndex    int              `json:"face_index"`
	Axes         []AxisCoordinate `json:"axes"`
	SourceDigest string           `json:"source_digest"`
}

// Validate checks the plan's shape without IO. Bounds and support are checked
// against the source again when executing it.
func (p PreparationPlan) Validate() error {
	digest, err := hex.DecodeString(p.SourceDigest)
	if err != nil || len(digest) != 32 || p.FaceIndex < 0 {
		return fmt.Errorf("%w: preparation plan needs a face and SHA-256 source digest", ErrInvalidRequest)
	}
	previous := ""
	for _, a := range p.Axes {
		if !axisTag(a.Tag) || a.Tag <= previous || math.IsNaN(a.Value) || math.IsInf(a.Value, 0) {
			return fmt.Errorf("%w: plan axes must be unique, sorted and finite", ErrInvalidRequest)
		}
		previous = a.Tag
	}
	return nil
}

// Prepare executes this plan with explicit backend/cache policy. Nil backend is
// sufficient for static extraction; variable instancing needs FontTools.
func (p PreparationPlan) Prepare(ctx context.Context, source ScalableFont, backend *FontToolsBackend, cache *Cache) (*PreparedFont, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	axes := make(map[string]float64, len(p.Axes))
	for _, a := range p.Axes {
		axes[a.Tag] = a.Value
	}
	return Prepare(ctx, source, PrepareOptions{FaceIndex: &p.FaceIndex, Axes: axes, ExpectedDigest: p.SourceDigest, FontTools: backend, Cache: cache})
}
