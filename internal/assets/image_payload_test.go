package assets

import "testing"

// TestImagePayloadLooksValid pins the check that keeps a 200 HTML error page (or
// a truncated body) out of the artwork cache: the file is written once and every
// later sync skips it because it exists.
func TestImagePayloadLooksValid(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n" + "rest of the png")
	webp := []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")
	html := []byte("<!DOCTYPE html><html>rate limited</html>")

	cases := []struct {
		name string
		raw  []byte
		dest string
		want bool
	}{
		{name: "png", raw: png, dest: "icon.png", want: true},
		{name: "html as png", raw: html, dest: "icon.png", want: false},
		{name: "empty", raw: nil, dest: "icon.png", want: false},
		{name: "webp", raw: webp, dest: "shot.webp", want: true},
		{name: "png as webp", raw: png, dest: "shot.webp", want: false},
		{name: "unknown extension", raw: html, dest: "file.bin", want: true},
	}
	for _, tc := range cases {
		if got := imagePayloadLooksValid(tc.raw, tc.dest); got != tc.want {
			t.Errorf("%s: imagePayloadLooksValid(%q, %q) = %v, want %v",
				tc.name, tc.raw, tc.dest, got, tc.want)
		}
	}
}
