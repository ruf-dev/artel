package cmds

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ruf-dev/artel/internal/browserhub"
)

func browserControl(kind string, args []string) error {
	fs := flag.NewFlagSet(kind, flag.ContinueOnError)
	js := fs.String("js", "", "JavaScript")
	contextId := fs.String("context", "", "context id")
	out := fs.String("out", "", "output file")
	crop := fs.String("crop", "", "crop rectangle")
	scale := fs.Float64("scale", 1, "scale factor")
	asJson := fs.Bool("json", false, "JSON output")
	text := fs.String("text", "", "clipboard text")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	switch kind {
	case "open":
		if len(pos) != 2 {
			return errors.New("usage: browser open <name> <url>")
		}
	case "eval":
		if len(pos) < 1 || len(pos) > 2 || (*js == "" && len(pos) != 2) || (*js != "" && len(pos) != 1) {
			return errors.New("usage: browser eval <name> --js <code>")
		}
		if *js == "" {
			*js = pos[1]
		}
	case "screenshot":
		if len(pos) != 1 {
			return errors.New("usage: browser screenshot <name>")
		}
	case "clipboard":
		if len(pos) != 2 || (pos[0] != "get" && pos[0] != "set") {
			return errors.New("usage: browser clipboard get|set <name>")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	switch kind {
	case "open":
		result, err := browserhub.BrowserOpen(ctx, pos[0], pos[1])
		if err != nil {
			return err
		}
		if *asJson {
			return printJson(result)
		}
		var v map[string]string
		err = json.Unmarshal(result, &v)
		if err != nil {
			return err
		}
		fmt.Printf("Context: %s\nURL: %s\n", v["context"], v["url"])
		return nil
	case "eval":
		result, err := browserhub.BrowserEval(ctx, pos[0], *js, *contextId)
		if err != nil {
			return err
		}
		return printJson(result)
	case "clipboard":
		if pos[0] == "get" {
			value, err := browserhub.ClipboardGet(ctx, pos[1])
			if err != nil {
				return err
			}
			fmt.Print(value)
			return nil
		}
		supplied := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "text" {
				supplied = true
			}
		})
		if !supplied {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			*text = string(b)
		}
		return browserhub.ClipboardSet(ctx, pos[1], *text)
	case "screenshot":
		result, err := browserhub.BrowserScreenshot(ctx, pos[0], *contextId)
		if err != nil {
			return err
		}
		var v struct {
			Data string `json:"data"`
		}
		err = json.Unmarshal(result, &v)
		if err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(v.Data)
		if err != nil {
			return err
		}
		img, err := png.Decode(strings.NewReader(string(data)))
		if err != nil {
			return err
		}
		img, err = transformScreenshot(img, *crop, *scale)
		if err != nil {
			return err
		}
		if *out == "" {
			*out = "screenshot-" + pos[0] + ".png"
		}
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		err = png.Encode(f, img)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if *asJson {
			return printJson(map[string]string{"path": *out})
		}
		fmt.Println(*out)
		return nil
	}
	return nil
}
func transformScreenshot(img image.Image, crop string, scale float64) (image.Image, error) {
	bounds := img.Bounds()
	if crop != "" {
		parts := strings.Split(crop, ",")
		if len(parts) != 4 {
			return nil, errors.New("crop must be X,Y,W,H")
		}
		var v [4]int
		for i := range v {
			n, err := strconv.Atoi(parts[i])
			if err != nil {
				return nil, err
			}
			v[i] = n
		}
		if v[2] <= 0 || v[3] <= 0 {
			return nil, errors.New("crop dimensions must be positive")
		}
		bounds = bounds.Intersect(image.Rect(v[0], v[1], v[0]+v[2], v[1]+v[3]))
		if bounds.Empty() {
			return nil, errors.New("crop is outside image")
		}
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return nil, errors.New("scale must be positive")
	}
	w := int(math.Round(float64(bounds.Dx()) * scale))
	h := int(math.Round(float64(bounds.Dy()) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if scale == 1 {
		draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
		return dst, nil
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, img.At(bounds.Min.X+x*bounds.Dx()/w, bounds.Min.Y+y*bounds.Dy()/h))
		}
	}
	return dst, nil
}
