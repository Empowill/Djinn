package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/cli"
	"github.com/empowill/djinn/internal/server"
)

// soundPage is a tilasm that plays its sound at once, muted, from an audio element and from new Audio(), and tells
// the window how each went: what the media player said, and how far it played.
const soundPage = `<!doctype html><html><head><title>Sounds</title></head><body>
<audio id="tag" src="sons/la.wav"></audio>
<script>
(function () {
  const tell = (name, a, extra) => parent.postMessage({ soundTest: Object.assign({ name: name,
    error: a.error ? a.error.code : 0, time: a.currentTime, duration: a.duration }, extra) }, "*");
  const play = (name, a) => {
    a.muted = true;
    a.volume = 0;
    a.addEventListener("error", () => tell(name, a, {}));
    a.addEventListener("ended", () => tell(name, a, { ended: true }));
    a.play().catch((e) => tell(name, a, { refused: String(e) }));
  };
  play("audio element", document.getElementById("tag"));
  play("new Audio", new Audio("sons/la.wav"));
})();
</script></body></html>`

// TestNativeTilasmSound: a tilasm's sound plays in the window as from any http server (W1554). On Linux the window's
// engine, WebKitGTK, refused every sound of a tilasm framed at wails:// with the error 4 (MEDIA_ERR_SRC_NOT_SUPPORTED):
// its media player takes no custom scheme. Muted: the test makes no sound. Not parallel, like the other native tests:
// each opens a real window on the one display, and two at once would share its focus and the machine's WebKit.
func TestNativeTilasmSound(t *testing.T) {
	binary := os.Getenv("DJINN_E2E_NATIVE")
	if binary == "" {
		t.Skip("opens a native window: run it with go tool task e2e-native")
	}
	d := start(t, binary)
	eventually(t, 30*time.Second, func() error {
		var page struct {
			Up bool `json:"up"`
		}
		if err := d.eval(`return { up: !!document.querySelector(".wish-app") };`, &page); err != nil {
			return err
		}
		if !page.Up {
			return fmt.Errorf("the interface is not up yet")
		}
		return nil
	})

	addr, err := server.ReadAddr(d.home)
	if err != nil {
		t.Fatal(err)
	}
	client, base, err := cli.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	made, err := planv1connect.NewWishServiceClient(client, base).
		Make(ctx, connect.NewRequest(&planv1.WishServiceMakeRequest{Title: "Sounds " + d.token[:8]}))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sons"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(soundPage), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sons", "la.wav"), tone(0.6), 0o600); err != nil {
		t.Fatal(err)
	}
	tilasms := planv1connect.NewTilasmServiceClient(client, base)
	put, err := tilasms.Put(ctx, connect.NewRequest(&planv1.TilasmServicePutRequest{
		Wish: made.Msg.GetWish().GetId(), Path: dir, Title: "Sounds",
	}))
	if err != nil {
		t.Fatal(err)
	}
	// The window keeps what the frame tells, from before the frame opens.
	var none struct{}
	if err := d.eval(`window.soundTests = [];
		window.addEventListener("message", (e) => { if (e.data && e.data.soundTest) window.soundTests.push(e.data.soundTest); });
		return {};`, &none); err != nil {
		t.Fatal(err)
	}
	if _, err := tilasms.Open(ctx, connect.NewRequest(&planv1.TilasmServiceOpenRequest{
		Tilasm: &planv1.TilasmRef{Ref: &planv1.TilasmRef_Id{Id: put.Msg.GetTilasm().GetId()}},
	})); err != nil {
		t.Fatal(err)
	}

	type played struct {
		Name     string  `json:"name"`
		Error    int     `json:"error"`
		Refused  string  `json:"refused"`
		Ended    bool    `json:"ended"`
		Time     float64 `json:"time"`
		Duration float64 `json:"duration"`
	}
	eventually(t, 30*time.Second, func() error {
		var page struct {
			Tests []played `json:"tests"`
			Frame string   `json:"frame"`
		}
		if err := d.eval(`return { tests: window.soundTests,
			frame: document.querySelector("iframe.tilasm-frame")?.src ?? "" };`, &page); err != nil {
			return err
		}
		ended := map[string]bool{}
		for _, p := range page.Tests {
			if p.Error != 0 || p.Refused != "" {
				t.Fatalf("%s did not play in the frame at %s: error %d, refused %q", p.Name, page.Frame, p.Error, p.Refused)
			}
			if p.Ended && p.Duration > 0.5 && p.Time >= 0.95*p.Duration {
				ended[p.Name] = true
			}
		}
		if !ended["audio element"] || !ended["new Audio"] {
			return fmt.Errorf("not played to the end yet in the frame at %q: %+v", page.Frame, page.Tests)
		}
		if runtime.GOOS == "linux" && !strings.HasPrefix(page.Frame, "http://127.0.0.1:") {
			return fmt.Errorf("the frame is at %q, not on the window's tilasm server", page.Frame)
		}
		return nil
	})
}

// tone is a WAV file of seconds of a 440 Hz sine, 16-bit mono at 22050 Hz.
func tone(seconds float64) []byte {
	const rate = 22050
	n := int(seconds * rate)
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + 2*n))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1)) // PCM
	w(uint16(1)) // mono
	w(uint32(rate))
	w(uint32(2 * rate))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(2 * n))
	for i := range n {
		w(int16(8000 * math.Sin(2*math.Pi*440*float64(i)/rate)))
	}
	return b.Bytes()
}
