package main

import (
	"image"
	"image/draw"
	_ "image/png"
	"log"
	"os"

	"github.com/cshum/vipsgen/v2/examples/testdata"
	"github.com/cshum/vipsgen/v2/vips"
)

// goImageToVips converts any image.Image to a *vips.Image via NewImageFromMemoryCopy.
// It normalizes to NRGBA (4-band, 8-bit) before handing off to libvips.
// The sRGB interpretation is explicitly restored after loading, which
// always assigns VIPS_INTERPRETATION_MULTIBAND
func goImageToVips(src image.Image) (*vips.Image, error) {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()

	// Fast path: already *image.NRGBA with zero origin and contiguous stride
	if n, ok := src.(*image.NRGBA); ok && bounds.Min.X == 0 && bounds.Min.Y == 0 && n.Stride == w*4 {
		return newVipsFromRawRGBA(n.Pix[:w*h*4], w, h) // a sub-image's Pix runs past its last row
	}

	// Slow path: normalize any image.Image to NRGBA via draw.Draw
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Bounds(), src, bounds.Min, draw.Src)
	return newVipsFromRawRGBA(nrgba.Pix, w, h)
}

// newVipsFromRawRGBA copies pix into libvips and restores the sRGB interpretation.
//
// NewImageFromMemoryCopy, not NewImageFromMemory: the image this returns outlives
// pix, which on the slow path is a local slice. NewImageFromMemory does not copy, so
// libvips would read pix after it was collected. Choose NewImageFromMemory only when
// the caller keeps the slice alive and unchanged until every derived image is closed.
//
// The metadata-only Copy corrects the default VIPS_INTERPRETATION_MULTIBAND.
func newVipsFromRawRGBA(pix []byte, w, h int) (*vips.Image, error) {
	img, err := vips.NewImageFromMemoryCopy(pix, w, h, 4)
	if err != nil {
		return nil, err
	}
	defer img.Close()
	return img.Copy(&vips.CopyOptions{Interpretation: vips.InterpretationSrgb})
}

// vipsToGoImage converts a *vips.Image back to *image.NRGBA via WriteToMemory.
// The caller is responsible for ensuring the image is in a compatible format
// (e.g. sRGB, uchar bands) before calling this.
func vipsToGoImage(img *vips.Image) (*image.NRGBA, error) {
	buf, err := img.WriteToMemory()
	if err != nil {
		return nil, err
	}
	nrgba := &image.NRGBA{
		Pix:    buf,
		Stride: img.Width() * img.Bands(),
		Rect:   image.Rect(0, 0, img.Width(), img.Height()),
	}
	return nrgba, nil
}

func main() {
	// Open a local PNG as a Go image.Image
	f, err := os.Open(testdata.Path("gopher.png"))
	if err != nil {
		log.Fatalf("Failed to open image: %v", err)
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		log.Fatalf("Failed to decode image: %v", err)
	}

	// Import: Go image.Image → vips.Image
	vipsImg, err := goImageToVips(src)
	if err != nil {
		log.Fatalf("Failed to import image: %v", err)
	}
	defer vipsImg.Close()
	log.Printf("Imported image: %dx%d, bands=%d", vipsImg.Width(), vipsImg.Height(), vipsImg.Bands())

	// Process with libvips
	if err = vipsImg.Resize(0.5, nil); err != nil {
		log.Fatalf("Failed to resize: %v", err)
	}
	if err = vipsImg.Flatten(&vips.FlattenOptions{
		Background: []float64{255, 255, 0}, // yellow background
	}); err != nil {
		log.Fatalf("Failed to flatten: %v", err)
	}
	log.Printf("Processed image: %dx%d", vipsImg.Width(), vipsImg.Height())

	// Export: vips.Image → Go image.NRGBA via WriteToMemory
	goImg, err := vipsToGoImage(vipsImg)
	if err != nil {
		log.Fatalf("Failed to export image: %v", err)
	}
	log.Printf("Exported to Go image: %dx%d, pix len=%d",
		goImg.Bounds().Dx(), goImg.Bounds().Dy(), len(goImg.Pix))

	// Also save to disk via libvips
	if err = vipsImg.Jpegsave("gopher.jpg", nil); err != nil {
		log.Fatalf("Failed to save: %v", err)
	}
	log.Println("Successfully saved gopher.jpg")
}
