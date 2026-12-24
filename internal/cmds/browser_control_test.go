package cmds

import (
	"image"
	"testing"
)

func TestScreenshotTransform(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 500, 400))
	got, err := transformScreenshot(img, "0,0,400,300", 0.5)
	if err != nil || got.Bounds().Dx() != 200 || got.Bounds().Dy() != 150 {
		t.Fatalf("%v %v", got, err)
	}
	got, err = transformScreenshot(img, "450,350,100,100", 1)
	if err != nil || got.Bounds().Dx() != 50 {
		t.Fatalf("%v %v", got, err)
	}
	_, err = transformScreenshot(img, "900,900,10,10", 1)
	if err == nil {
		t.Fatal("expected out of bounds error")
	}
}
func TestBrowserControlValidation(t *testing.T) {
	for _, command := range []string{"open", "eval", "screenshot", "clipboard"} {
		if err := Browser([]string{command, "--help"}); err != nil {
			t.Fatal(err)
		}
		if err := Browser([]string{command}); err == nil {
			t.Fatalf("%s accepted missing arguments", command)
		}
	}
}
