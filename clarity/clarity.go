// Package clarity tells how much a webcam image shows, so that a night image
// or a foggy one can be told from a view of the volcano without looking at it.
//
// It is calibrated on the images of the ASHCAM webcams, and gives the same
// answer for an image and for its thumbnail.
package clarity

import (
	"image"
	"image/draw"
)

const (
	// Clear is the [Detail] from which an image shows its volcano well. Fog is
	// around 3.
	Clear = 6
	// MinBrightness is the mean brightness, out of 255, under which an image
	// is black: a night image, whose [Detail] is 0.
	MinBrightness = 72
)

// Detail is how much a picture shows: 0 for a black one, 1 for a flat one,
// around 3 for fog and [Clear] or more for a view.
//
// It is how much the pixels of the picture differ from their neighbors once it
// is shrunk to the 150 pixels of a thumbnail. Shrinking averages out the noise
// of a dark image, which would count as detail otherwise.
func Detail(picture image.Image) float64 {
	bounds := picture.Bounds()
	var luma []uint8
	var stride int
	if decoded, ok := picture.(*image.YCbCr); ok {
		luma, stride = decoded.Y, decoded.YStride
	} else {
		gray := image.NewGray(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
		draw.Draw(gray, gray.Rect, picture, bounds.Min, draw.Src)
		luma, stride = gray.Pix, gray.Stride
	}
	block := max(bounds.Dx()/150, 1)
	width, height := bounds.Dx()/block, bounds.Dy()/block
	// It takes a neighbor on the right and one below.
	if width < 2 || height < 2 {
		return 0
	}
	small := make([]int, width*height)
	for i := range small {
		for dy := range block {
			row := luma[(i/width*block+dy)*stride+i%width*block:]
			for dx := range block {
				small[i] += int(row[dx])
			}
		}
		small[i] /= block * block
	}
	var brightness, differences int
	for y := range height - 1 {
		for x := range width - 1 {
			here, right, below := small[y*width+x], small[y*width+x+1], small[(y+1)*width+x]
			brightness += here
			differences += max(here-right, right-here) + max(here-below, below-here)
		}
	}
	pixels := (width - 1) * (height - 1)
	if brightness/pixels < MinBrightness {
		return 0
	}
	// A bright picture always beats a black one.
	return float64(differences)/float64(pixels) + 1
}
