package appicon

import "image"

// iconImage turns an icon's pixels, as Windows' GetDIBits gives them (32
// bits a pixel, blue-green-red-alpha, top row first), into an image. Icons
// with an alpha channel keep it (icon alpha is not premultiplied). Older
// icons have none, every alpha byte zero; their transparency is the AND
// mask (same layout, white where the icon is transparent), when there is
// one.
func iconImage(color, mask []byte, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := w * h * 4
	if len(color) < n {
		return img
	}
	hasAlpha := false
	for i := 3; i < n; i += 4 {
		if color[i] != 0 {
			hasAlpha = true
			break
		}
	}
	for i := 0; i < n; i += 4 {
		a := color[i+3]
		if !hasAlpha {
			a = 0xFF
			if len(mask) >= n && mask[i] != 0 {
				a = 0
			}
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = color[i+2], color[i+1], color[i], a
	}
	return img
}
