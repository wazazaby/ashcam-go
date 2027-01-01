package clarity

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"testing"
)

// filled returns a picture of one gray, with a quarter of it of another.
func filled(size image.Rectangle, y, quarter uint8) *image.Gray {
	picture := image.NewGray(size)
	draw.Draw(picture, size, image.NewUniform(color.Gray{y}), image.Point{}, draw.Src)
	draw.Draw(picture, image.Rectangle{size.Min, size.Min.Add(size.Size().Div(2))}, image.NewUniform(color.Gray{quarter}), image.Point{}, draw.Src)
	return picture
}

func TestDetail(t *testing.T) {
	// A picture is rated as its thumbnail: 300 pixels are averaged two by two,
	// and the two edges of the quarter are each 75 long there.
	edges := func(difference float64) float64 { return 1 + 2*75*difference/(149*149) }
	for name, test := range map[string]struct {
		picture image.Image
		want    float64
	}{
		"a flat picture":                    {filled(image.Rect(0, 0, 300, 300), 200, 200), 1},
		"a darker quarter":                  {filled(image.Rect(0, 0, 300, 300), 200, 100), edges(100)},
		"a brighter quarter":                {filled(image.Rect(0, 0, 300, 300), 100, 200), edges(100)},
		"a picture that starts elsewhere":   {filled(image.Rect(40, 70, 340, 370), 200, 100), edges(100)},
		"a picture in colors":               {colored(filled(image.Rect(0, 0, 300, 300), 200, 100)), edges(100)},
		"a picture that is not shrunk":      {filled(image.Rect(0, 0, 150, 150), 200, 100), edges(100)},
		"a picture shrunk three times":      {filled(image.Rect(0, 0, 450, 450), 200, 100), edges(100)},
		"a picture too wide by a pixel":     {filled(image.Rect(0, 0, 301, 300), 200, 200), 1},
		"a picture at the brightness":       {filled(image.Rect(0, 0, 300, 300), MinBrightness, MinBrightness), 1},
		"a picture under the brightness":    {filled(image.Rect(0, 0, 300, 300), MinBrightness-1, MinBrightness-1), 0},
		"a black picture with a lit corner": {filled(image.Rect(0, 0, 300, 300), 0, 255), 0},
		"two pixels by two":                 {filled(image.Rect(0, 0, 2, 2), 200, 100), 201},
		"a picture one pixel wide":          {filled(image.Rect(0, 0, 1, 300), 200, 200), 0},
		"a picture one pixel high":          {filled(image.Rect(0, 0, 300, 1), 200, 200), 0},
		"no picture":                        {image.NewGray(image.Rectangle{}), 0},
	} {
		if got := Detail(test.picture); math.Abs(got-test.want) > 0.001 {
			t.Errorf("got %v for %s, want %v", got, name, test.want)
		}
	}

	// A dark image is all noise, which is not detail: shapes are. The answer
	// is the same for what a JPEG decodes to.
	for name, want := range map[string]bool{"noise": false, "shapes": true} {
		noisy := image.NewGray(image.Rect(5, 5, 1505, 1005))
		for i := range noisy.Pix {
			noisy.Pix[i] = uint8(100 + rand.IntN(60))
			if name == "shapes" && i%noisy.Stride/50%2 == 0 {
				noisy.Pix[i] = 250
			}
		}
		var encoded bytes.Buffer
		jpeg.Encode(&encoded, noisy, nil)
		decoded, _ := jpeg.Decode(&encoded)
		if _, ok := decoded.(*image.YCbCr); name == "noise" && ok {
			t.Fatalf("got a %T from a gray JPEG, the test needs one in colors too", decoded)
		}
		var inColors bytes.Buffer
		jpeg.Encode(&inColors, colored(noisy), nil)
		photo, _ := jpeg.Decode(&inColors)
		if _, ok := photo.(*image.YCbCr); !ok {
			t.Fatalf("got a %T from a JPEG in colors, want a YCbCr", photo)
		}
		for _, picture := range []image.Image{noisy, decoded, photo} {
			if shows := Detail(picture); shows <= 1 || shows >= Clear != want {
				t.Errorf("got %v for %s in a %T, want clear %v", shows, name, picture, want)
			}
		}
		// A thumbnail tells the same as its image.
		thumb := image.NewGray(image.Rect(0, 0, 150, 100))
		for i := range thumb.Pix {
			sum := 0
			for dy := range 10 {
				for dx := range 10 {
					sum += int(noisy.Pix[(i/150*10+dy)*noisy.Stride+i%150*10+dx])
				}
			}
			thumb.Pix[i] = uint8(sum / 100)
		}
		if full, small := Detail(noisy), Detail(thumb); full != small {
			t.Errorf("got %v for %s and %v for its thumbnail", full, name, small)
		}
	}
}

func colored(gray *image.Gray) image.Image {
	picture := image.NewRGBA(gray.Rect)
	draw.Draw(picture, picture.Rect, gray, gray.Rect.Min, draw.Src)
	return picture
}

// A picture of any size shows nothing, or 1 and more.
func FuzzDetail(f *testing.F) {
	f.Add(uint16(1), uint16(1), []byte{0})
	f.Add(uint16(2), uint16(2), []byte{72, 73, 255, 0})
	f.Add(uint16(301), uint16(7), []byte{200, 10})
	f.Fuzz(func(t *testing.T, width, height uint16, pixels []byte) {
		gray := image.NewGray(image.Rect(0, 0, int(width%1024), int(height%1024)))
		for i := range gray.Pix {
			if len(pixels) > 0 {
				gray.Pix[i] = pixels[i%len(pixels)]
			}
		}
		moved := gray.SubImage(gray.Rect.Inset(1))
		for _, picture := range []image.Image{gray, moved} {
			if shows := Detail(picture); math.IsNaN(shows) || shows < 0 || shows > 511 || (shows > 0 && shows < 1) {
				t.Errorf("got %v for a picture of %v", shows, picture.Bounds())
			}
		}
	})
}
