package admin

import (
	"errors"
	"testing"
)

func FuzzParseMapSave(f *testing.F) {
	f.Add(`{"width":10,"height":10,"aisles":[],"walls":[]}`)
	f.Add(`{"width":5,"height":50,"aisles":[{"x":1,"y":2,"item_ids":["11111111-1111-4111-8111-111111111111","bad"]}],"walls":[{"x":0,"y":0}]}`)
	f.Add(`{"width":0,"height":0}`)
	f.Add(`{"width":51,"height":5}`)
	f.Add(`not json`)
	f.Fuzz(func(t *testing.T, raw string) {
		input, err := parseMapSave(raw)
		if errors.Is(err, errInvalidMapDimensions) {
			if input.Width != 0 || input.Height != 0 || len(input.Aisles) != 0 {
				t.Fatalf("rejected payload returned input %+v", input)
			}
			return
		}
		if err != nil {
			return // invalid JSON
		}
		if input.Width < 5 || input.Width > 50 || input.Height < 5 || input.Height > 50 {
			t.Fatalf("out-of-range dimensions accepted: %dx%d", input.Width, input.Height)
		}
	})
}