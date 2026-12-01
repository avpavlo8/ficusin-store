package integration

// The seller CDN can change individual pixels through resizing and WebP
// recompression. For readback of added files, compare neighboring pixels as a
// block. The same aspect ratio and a close color profile are still required.
// The stricter matcher selects any files to be removed.
func matchesWildberriesReadback(a, b catalogPhotoSample) bool {
	if !a.sameAspect(b) {
		return false
	}
	const block = 2
	const channels = (catalogPhotoSampleSize / block) * (catalogPhotoSampleSize / block) * 3
	var sum, outliers, rawDiff int
	for y := 0; y < catalogPhotoSampleSize; y += block {
		for x := 0; x < catalogPhotoSampleSize; x += block {
			for channel := 0; channel < 3; channel++ {
				var diff int
				for dy := range block {
					for dx := range block {
						i := a.pixels.PixOffset(x+dx, y+dy) + channel
						d := int(a.pixels.Pix[i]) - int(b.pixels.Pix[i])
						diff += d
						rawDiff += max(d, -d)
					}
				}
				sum += max(diff, -diff)
				if max(diff, -diff) > 20*block*block {
					outliers++
				}
			}
		}
	}
	return sum <= 10*channels*block*block &&
		rawDiff <= 12*channels*block*block &&
		outliers*100 <= 4*channels
}
