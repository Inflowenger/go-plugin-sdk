package formkit_test

import (
	"embed"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Inflowenger/go-plugin-sdk/formkit"
	"github.com/Inflowenger/go-plugin-sdk/sdkv1"
)

//go:embed testdata/query-builder.vue.js
var bundle embed.FS

const bundlePath = "testdata/query-builder.vue.js"

func TestRendererFSInlinesTheBundle(t *testing.T) {
	renderer, err := formkit.RendererFS(bundle, bundlePath)
	if err != nil {
		t.Fatalf("RendererFS: %v", err)
	}

	if renderer.Type != sdkv1.RendererRemote {
		t.Errorf("default renderer type = %q, want %q", renderer.Type, sdkv1.RendererRemote)
	}
	if !strings.Contains(renderer.Code, "export default function mount") {
		t.Errorf("Code does not carry the bundle: %.60q", renderer.Code)
	}
	if renderer.Module != "" {
		t.Errorf("an inlined renderer must not also name a Module, got %q", renderer.Module)
	}
	// The name says "vue", so the plugin should not have to repeat itself.
	if renderer.Framework != "vue" {
		t.Errorf("Framework = %q, want it guessed as \"vue\"", renderer.Framework)
	}
}

// An inline module is the bytes the host runs, so hashing it would only attest
// that a string equals itself. The field must stay empty even if a caller asks,
// so that an `integrity` on the wire always means "these bytes were fetched and
// checked".
func TestInlineRendererNeverCarriesIntegrity(t *testing.T) {
	renderer, err := formkit.RendererFS(bundle, bundlePath, formkit.Integrity("sha384-nonsense"))
	if err != nil {
		t.Fatalf("RendererFS: %v", err)
	}
	if renderer.Integrity != "" {
		t.Errorf("Integrity = %q, want it dropped for an inlined module", renderer.Integrity)
	}
}

func TestRendererOptions(t *testing.T) {
	renderer, err := formkit.RendererFS(bundle, bundlePath,
		formkit.Frame(),
		formkit.Framework("react"),
		formkit.Height(420),
		formkit.Timeout(8*time.Second),
		formkit.Elements("div", "button"),
		formkit.ExposeSettings(),
	)
	if err != nil {
		t.Fatalf("RendererFS: %v", err)
	}

	if renderer.Type != sdkv1.RendererFrame {
		t.Errorf("Type = %q, want %q", renderer.Type, sdkv1.RendererFrame)
	}
	if renderer.Framework != "react" {
		t.Errorf("explicit Framework should beat the filename guess, got %q", renderer.Framework)
	}
	if renderer.Height != 420 {
		t.Errorf("Height = %v, want 420", renderer.Height)
	}
	if renderer.TimeoutMS != 8000 {
		t.Errorf("TimeoutMS = %d, want 8000", renderer.TimeoutMS)
	}
	if len(renderer.Elements) != 2 {
		t.Errorf("Elements = %v, want two entries", renderer.Elements)
	}
	if !renderer.ExposeSettings {
		t.Error("ExposeSettings was not applied")
	}
}

func TestRendererURLWithIntegrity(t *testing.T) {
	hash, err := formkit.IntegrityOf(bundle, bundlePath)
	if err != nil {
		t.Fatalf("IntegrityOf: %v", err)
	}
	if !strings.HasPrefix(hash, "sha384-") {
		t.Errorf("hash = %q, want a sha384- prefix", hash)
	}

	renderer := formkit.RendererURL("https://plugin.example/ui.js", formkit.Integrity(hash))
	if renderer.Module != "https://plugin.example/ui.js" {
		t.Errorf("Module = %q", renderer.Module)
	}
	if renderer.Integrity != hash {
		t.Errorf("Integrity = %q, want %q", renderer.Integrity, hash)
	}
	if renderer.Code != "" {
		t.Error("a URL renderer must not also inline the source")
	}
}

func TestRendererFSReportsAMissingBundle(t *testing.T) {
	if _, err := formkit.RendererFS(bundle, "testdata/nope.js"); err == nil {
		t.Fatal("expected an error for a missing bundle")
	}
}

// The whole point of the field being optional: a form built without a renderer
// must serialise exactly as it did before the field existed, or every host that
// predates it starts seeing a key it does not know.
func TestFormWithoutRendererOmitsTheKey(t *testing.T) {
	form := formkit.New("Plain").Add(formkit.Text("name", "Name")).Build()

	encoded, err := json.Marshal(form)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "renderer") {
		t.Errorf("a form with no renderer emitted the key: %s", encoded)
	}
}

func TestFormWithRendererShipsBothDocuments(t *testing.T) {
	form := formkit.New("Run query").
		Add(formkit.TextArea("query", "Query").Required()).
		Renderer(formkit.MustRendererFS(bundle, bundlePath)).
		Build()

	// The declarative form is still there. It is the data contract the guest
	// writes into, and the dialog the host falls back to when the bundle will
	// not load — dropping it would make a bad deploy unconfigurable.
	if !strings.Contains(form.Jsonschema, `"query"`) {
		t.Errorf("schema lost its fields: %s", form.Jsonschema)
	}
	if !strings.Contains(form.Jsonui, "Control") {
		t.Errorf("UI schema lost its layout: %s", form.Jsonui)
	}
	if form.Renderer == nil || form.Renderer.Code == "" {
		t.Fatal("renderer was not attached to the built form")
	}
}
