package formkit

import (
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Inflowenger/go-plugin-sdk/sdkv1"
)

// Reading a compiled front-end bundle into a form document.
//
// Most dialogs are forms, and formkit's other half builds those from field
// declarations with no code involved. Some dialogs are not: a query builder, a
// row picker, a diff, a connection map, anything that has to measure or draw.
// For those a plugin ships JavaScript, and the host runs it in a sandbox.
//
// What the plugin ships is an ordinary ES module — whatever a bundler produced
// from Vue, React, Preact, Svelte or forty lines of plain DOM calls. The host
// imports it and calls its default export with a context. Nothing in this file
// knows or cares which framework it was: a bundle is bytes.
//
// Two ways to deliver those bytes, and the choice is mostly about deployment:
//
//   - [RendererFS] / [RendererFile] carry the module inline, in the form
//     document itself. Combined with go:embed this is the whole deployment
//     story — the dialog ships inside the binary, there is no asset host, no
//     CORS, no cache to invalidate, and no way for the bundle and the plugin
//     that serves it to be different versions. The cost is that the bytes
//     travel on every @form call, so it suits dialogs measured in tens of
//     kilobytes rather than a framework runtime.
//   - [RendererURL] points at a module the plugin serves. The form document
//     stays tiny and the browser caches the bundle across calls, which is what
//     a Vue or React guest wants. Pair it with [IntegrityOf] so the host can
//     verify it got the bytes you built.
//
// A worked example, with the bundle compiled into the binary:
//
//	//go:embed ui/dist/query-builder.js
//	var queryUI embed.FS
//
//	form := formkit.New("Run query").Add(
//		formkit.TextArea("query", "Query").Required(),
//	).Renderer(
//		formkit.MustRendererFS(queryUI, "ui/dist/query-builder.js",
//			formkit.Framework("vue"),
//			formkit.Timeout(8*time.Second),
//		),
//	).Build()
//
// The form still declares its fields. That is not redundancy — it is the data
// contract the guest writes into, and it is the dialog the host falls back to
// if the bundle fails to load. A renderer without a schema behind it is a node
// that becomes unconfigurable the first time a CDN has a bad day.

// RendererOption adjusts a renderer built by one of the constructors below.
type RendererOption func(*sdkv1.Renderer)

// Frame asks for the iframe renderer instead of the default Worker one.
//
// Choose it only when the guest needs a real document: canvas or WebGL, layout
// measurement, a third-party widget that sizes itself. Everything else is
// better served by the default, which inherits the host's styling instead of
// having it copied in and has no frame edge for a pop-up to be clipped at.
func Frame() RendererOption {
	return func(r *sdkv1.Renderer) { r.Type = sdkv1.RendererFrame }
}

// Framework records what the bundle was built from, for diagnostics.
func Framework(name string) RendererOption {
	return func(r *sdkv1.Renderer) { r.Framework = name }
}

// Height fixes the dialog's height in pixels. Omitted, the content decides.
func Height(pixels int) RendererOption {
	return func(r *sdkv1.Renderer) { r.Height = pixels }
}

// Timeout caps how long the guest has to start before the host falls back to
// the declarative form.
func Timeout(d time.Duration) RendererOption {
	return func(r *sdkv1.Renderer) { r.TimeoutMS = int(d.Milliseconds()) }
}

// Elements narrows the element names this guest may create.
//
// A reduction only: a name the host does not already offer is ignored rather
// than granted. Worth doing for a dialog that draws a known, small set of
// things, because it turns "this guest could render anything" into a list a
// reviewer can read.
func Elements(names ...string) RendererOption {
	return func(r *sdkv1.Renderer) { r.Elements = append(r.Elements, names...) }
}

// ExposeSettings asks the host to hand the settings profile to the guest.
//
// Think twice. The profile is credentials, the guest is the code being
// isolated, and a guest that needs to reach its own service already can:
// ctx.call goes out through the host, which attaches the profile on the way. A
// guest needs this only when it must *display* something from the profile,
// such as which account is connected.
func ExposeSettings() RendererOption {
	return func(r *sdkv1.Renderer) { r.ExposeSettings = true }
}

// Integrity sets the Subresource-Integrity hash the host checks before running
// a URL-served module. See [IntegrityOf] to compute one from the built file.
func Integrity(hash string) RendererOption {
	return func(r *sdkv1.Renderer) { r.Integrity = hash }
}

// RendererFS reads a bundle out of an fs.FS — almost always a go:embed one.
//
// This is the constructor to reach for by default. The dialog ends up inside
// the binary, so it is impossible to deploy a plugin whose UI is a different
// version from its handlers, and there is nothing to serve, cache or
// CORS-configure.
func RendererFS(fsys fs.FS, name string, options ...RendererOption) (*sdkv1.Renderer, error) {
	source, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("formkit: reading renderer %q: %w", name, err)
	}
	return rendererFromSource(name, source, options...)
}

// MustRendererFS is [RendererFS] for an embedded bundle, where a missing file
// is a build error rather than a runtime condition.
//
// Safe to use with go:embed precisely because the compiler has already proved
// the file is there; use [RendererFS] for anything read at runtime.
func MustRendererFS(fsys fs.FS, name string, options ...RendererOption) *sdkv1.Renderer {
	renderer, err := RendererFS(fsys, name, options...)
	if err != nil {
		panic(err.Error())
	}
	return renderer
}

// RendererFile reads a bundle from disk at call time.
//
// For development, where it lets a rebuilt bundle be picked up without
// restarting the plugin. Prefer [RendererFS] in anything shipped: a path read
// at runtime is a path that can be wrong on someone else's machine.
func RendererFile(path string, options ...RendererOption) (*sdkv1.Renderer, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("formkit: reading renderer %q: %w", path, err)
	}
	return rendererFromSource(path, source, options...)
}

// RendererURL points at a module the plugin serves itself.
//
// The right choice once the bundle carries a framework runtime, since the
// browser then caches it across every call instead of re-reading it with each
// form. Pair it with [IntegrityOf] against the built artifact.
func RendererURL(url string, options ...RendererOption) *sdkv1.Renderer {
	renderer := &sdkv1.Renderer{Type: sdkv1.RendererRemote, Module: url}
	for _, option := range options {
		option(renderer)
	}
	return renderer
}

// IntegrityOf returns the "sha384-…" hash of a file, for [Integrity].
//
// Run it against the same artifact the URL serves, at build time or at start-up
// — the point is that the hash is computed from the bytes you built, not from
// the bytes the host happened to receive.
func IntegrityOf(fsys fs.FS, name string) (string, error) {
	source, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", fmt.Errorf("formkit: hashing %q: %w", name, err)
	}
	return integrityOf(source), nil
}

func integrityOf(source []byte) string {
	sum := sha512.Sum384(source)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// rendererFromSource is the shared tail of the two inline constructors.
func rendererFromSource(name string, source []byte, options ...RendererOption) (*sdkv1.Renderer, error) {
	if len(source) == 0 {
		return nil, fmt.Errorf("formkit: renderer %q is empty", name)
	}

	renderer := &sdkv1.Renderer{
		Type:      sdkv1.RendererRemote,
		Code:      string(source),
		Framework: guessFramework(name),
	}
	for _, option := range options {
		option(renderer)
	}

	// An inline module is already the bytes the host will run, so a hash of it
	// would only attest that a string equals itself. Integrity is meaningful
	// for a URL, where the bytes are fetched from somewhere else.
	renderer.Integrity = ""

	return renderer, nil
}

// guessFramework reads the usual build-output names so the common case needs no
// option. Only a hint, and always overridden by an explicit [Framework].
func guessFramework(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "vue"):
		return "vue"
	case strings.Contains(lower, "react"):
		return "react"
	case strings.Contains(lower, "preact"):
		return "preact"
	case strings.Contains(lower, "svelte"):
		return "svelte"
	default:
		return ""
	}
}
