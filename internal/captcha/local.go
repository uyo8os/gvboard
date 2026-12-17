package captcha

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/big"
)

// Avoid look-alike characters. Each glyph has seven rows of five bits.
const alphabet = "23456789ACDEFHJKMNPQRTUVWXY"

var glyphs = map[byte][7]byte{
	'2': {14, 17, 1, 2, 4, 8, 31}, '3': {30, 1, 1, 14, 1, 1, 30},
	'4': {2, 6, 10, 18, 31, 2, 2}, '5': {31, 16, 16, 30, 1, 1, 30},
	'6': {6, 8, 16, 30, 17, 17, 14}, '7': {31, 1, 2, 4, 8, 8, 8},
	'8': {14, 17, 17, 14, 17, 17, 14}, '9': {14, 17, 17, 15, 1, 2, 12},
	'A': {14, 17, 17, 31, 17, 17, 17}, 'C': {14, 17, 16, 16, 16, 17, 14},
	'D': {30, 17, 17, 17, 17, 17, 30}, 'E': {31, 16, 16, 30, 16, 16, 31},
	'F': {31, 16, 16, 30, 16, 16, 16}, 'H': {17, 17, 17, 31, 17, 17, 17},
	'J': {7, 2, 2, 2, 2, 18, 12}, 'K': {17, 18, 20, 24, 20, 18, 17},
	'M': {17, 27, 21, 21, 17, 17, 17}, 'N': {17, 25, 25, 21, 19, 19, 17},
	'P': {30, 17, 17, 30, 16, 16, 16}, 'Q': {14, 17, 17, 17, 21, 18, 13},
	'R': {30, 17, 17, 30, 20, 18, 17}, 'T': {31, 4, 4, 4, 4, 4, 4},
	'U': {17, 17, 17, 17, 17, 17, 14}, 'V': {17, 17, 17, 17, 10, 10, 4},
	'W': {17, 17, 17, 21, 21, 21, 10}, 'X': {17, 17, 10, 4, 10, 17, 17},
	'Y': {17, 17, 10, 4, 4, 4, 4},
}

// NewImage returns a PNG data URL. Only the caller's temporary store gets the answer.
func NewImage() (imageURL, answer string, err error) {
	const width, height = 150, 46
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{244, 248, 252, 255}), image.Point{}, draw.Src)
	var noise [512]byte
	rand.Read(noise[:])
	for i := 0; i < 420; i += 2 {
		img.SetRGBA(int(noise[i])*width/256, int(noise[i+1])%height, color.RGBA{135, 158, 190, 255})
	}
	var code [5]byte
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", "", err
		}
		code[i] = alphabet[n.Int64()]
		seed := noise[420+i*4:]
		left, top := 8+i*28+int(seed[0]%4), 5+int(seed[1]%8)
		tilt := (float64(seed[2])/255 - 0.5) * 0.4
		ink := color.RGBA{30 + seed[3]%55, 42 + seed[1]%50, 70 + seed[2]%70, 255}
		for y := 0; y < 28; y++ {
			for x := 0; x < 20; x++ {
				if glyphs[code[i]][y/4]&(16>>(x/4)) != 0 {
					dx := int(math.Round(float64(y-14) * tilt))
					dy := int(math.Round(1.6 * math.Sin(float64(x)/6+float64(seed[3]))))
					img.SetRGBA(left+x+dx, top+y+dy, ink)
				}
			}
		}
	}
	for _, phase := range noise[480:482] {
		for x := 0; x < width; x++ {
			y := height/2 + int(12*math.Sin(float64(x)/23+float64(phase)))
			img.SetRGBA(x, y, color.RGBA{103, 123, 159, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), string(code[:]), nil
}
