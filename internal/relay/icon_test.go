package relay_test

// A plugin icon of another station arrives as the image that station served, and nothing else does.

import (
	"net/http"
	"testing"
)

const iconRest = "plugins/github/icon"

// A PNG signature and bytes that are not UTF-8, so a text or JSON pass would change them.
const pngBytes = "\x89PNG\r\n\x1a\n\x00\xff\xfe\x80"

func TestARelayedIconKeepsItsImageTypeAndHeaders(t *testing.T) {
	t.Parallel()
	for contentType, image := range map[string]string{
		"image/png":     pngBytes,
		"image/svg+xml": `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`,
	} {
		t.Run(contentType, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(http.StatusOK, contentType, image))
			bd := newBoard(t, b)
			rec := bd.send(t, http.MethodGet, fleetPath(bID, iconRest), "")
			if rec.Code != http.StatusOK || rec.Body.String() != image {
				t.Fatalf("answered %d %q, want 200 and the station's bytes", rec.Code, rec.Body)
			}
			for header, want := range map[string]string{
				"Content-Type":            contentType,
				"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; sandbox",
				"X-Content-Type-Options":  "nosniff",
				"Cache-Control":           "no-cache",
			} {
				if got := rec.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			if got := b.one(t); got.path != "/api/v1/"+iconRest || got.authorization != "Bearer "+boardToken {
				t.Errorf("the station got %+v", got)
			}
		})
	}
}

func TestARelayedMissingIconKeepsTheStationsError(t *testing.T) {
	t.Parallel()
	b := newStation(t, answers(http.StatusNotFound, "application/json", `{"error":"no icon here"}`))
	msg := wantError(t, newBoard(t, b).send(t, http.MethodGet, fleetPath(bID, iconRest), ""), http.StatusNotFound)
	if msg != "no icon here" {
		t.Errorf("error = %q, want the station's own", msg)
	}
}

func TestARelayedIconThatIsNoImageIsRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status            int
		contentType, body string
	}{
		"JSON":             {http.StatusOK, "application/json", `{"ok":true}`},
		"HTML":             {http.StatusOK, "text/html", `<script>alert(1)</script>`},
		"another image":    {http.StatusOK, "image/gif", "GIF89a"},
		"an error in HTML": {http.StatusNotFound, "text/html", `<script>alert(1)</script>`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(c.status, c.contentType, c.body))
			wantError(t, newBoard(t, b).send(t, http.MethodGet, fleetPath(bID, iconRest), ""), http.StatusBadGateway)
		})
	}
}

func TestARefusedIconDoesNotCarryTheStationsCaching(t *testing.T) {
	t.Parallel()
	b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=86400")
		answers(http.StatusOK, "text/html", "<p>no</p>")(w, r)
	})
	rec := newBoard(t, b).send(t, http.MethodGet, fleetPath(bID, iconRest), "")
	wantError(t, rec, http.StatusBadGateway)
	if got := rec.Header().Get("Cache-Control"); got != "" {
		t.Errorf("Cache-Control = %q, want none", got)
	}
}

func TestAnIconRouteNamingThisStationIsAnsweredHere(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b)
	rec := bd.send(t, http.MethodGet, fleetPath(selfID, iconRest), "")
	want := seen{method: http.MethodGet, path: "/api/" + iconRest}
	if rec.Code != http.StatusTeapot || len(bd.local) != 1 || bd.local[0] != want {
		t.Errorf("answered %d, this station's routes got %+v, want %+v", rec.Code, bd.local, want)
	}
	b.none(t)
}
