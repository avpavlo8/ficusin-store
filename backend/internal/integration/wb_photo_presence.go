package integration

import (
	"context"
	"math"
)

// WB adjusts brightness and contrast when encoding the same content. Use
// this only for readback and avoiding duplicate additions. A correlation
// match never establishes ownership or permission to delete a seller image.
func (m *catalogPhotoMatcher) presence(ctx context.Context, source string, candidates []string) ([]int, error) {
	hits, err := m.matches(ctx, source, candidates)
	if err != nil || len(hits) != 0 || !m.wildberries || m.exactURLs || len(candidates) == 0 {
		return hits, err
	}
	a, err := m.sample(ctx, source)
	if err != nil {
		return nil, err
	}
	for i, url := range candidates {
		b, err := m.sample(ctx, url)
		if err != nil {
			return nil, err
		}
		if wbContrastMatch(a, b) {
			hits = append(hits, i)
		}
	}
	return hits, nil
}

func wbContrastMatch(a, b catalogPhotoSample) bool {
	w, h := int64(a.width)*int64(b.height), int64(b.width)*int64(a.height)
	if min(w, h) <= 0 || (max(w, h)-min(w, h))*100 > max(w, h) || a.pixels == nil || b.pixels == nil || len(a.pixels.Pix) != len(b.pixels.Pix) {
		return false
	}
	// Compare aligned RGB samples, excluding alpha. Require substantial
	// variation and bounded colour changes even for a near-perfect match.
	var x, y, xx, yy, xy, n, delta float64
	var sumsA, sumsB [3]float64
	for i, v := range a.pixels.Pix {
		if i%4 == 3 {
			continue
		}
		u, t := float64(v), float64(b.pixels.Pix[i])
		sumsA[i%4] += u
		sumsB[i%4] += t
		x += u
		y += t
		xx += u * u
		yy += t * t
		xy += u * t
		n++
		delta += math.Abs(u - t)
	}
	if n == 0 || delta > 20*n {
		return false
	}
	// Do not accept uniform backgrounds based on their colour alone.
	spatialX, spatialY := xx, yy
	for i := range sumsA {
		spatialX -= sumsA[i] * sumsA[i] * 3 / n
		spatialY -= sumsB[i] * sumsB[i] * 3 / n
	}
	if min(spatialX, spatialY) <= 100*n {
		return false
	}
	vx, vy := n*xx-x*x, n*yy-y*y
	return min(vx, vy) > 100*n*n && (n*xy-x*y) >= 0.999*math.Sqrt(vx*vy)
}
