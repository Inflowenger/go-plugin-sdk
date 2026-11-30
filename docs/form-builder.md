# Form builder — action & settings UIs

Every action a plugin exposes can carry a **form**: the dialog a user fills in on
the canvas to configure that node. Settings (onboarding) forms work the same way.
Forms are declarative — the plugin ships JSON, the front end renders it.

## The `FormBuilder`

```go
type FormBuilder struct {
    SubmitTo   string `json:"submit_to"`  // optional meta function for live validation
    Jsonui     string `json:"jsonui"`     // the UI Schema (layout / widgets)
    Jsonschema string `json:"jsonschema"` // the JSON Schema (data model / validation)
    Renderer   *Renderer `json:"renderer,omitempty"` // code UI (v0.2.9+)
}
```

- **`Jsonschema`** — a standard [JSON Schema](https://json-schema.org) describing
  the data your action expects. This defines fields, types, required-ness, and
  validation. It is exactly the shape that arrives back as the `body` of the
  request (see [protocol-inflowv1.md](protocol-inflowv1.md)).
- **`Jsonui`** — a **UI Schema** describing how to lay the fields out (groups,
  ordering, widgets, labels).
- **`SubmitTo`** — optionally, the name of a **meta function** to call for live
  validation as the user edits (see below).

## Rendering: JSON Forms + `x-inflow-ui`

Forms are rendered by [**JSON Forms**](https://jsonforms.io) — the schema + UI
schema pattern. Inflowenger ships a Vue 3 renderer set,
[`@inflowenger/plugin-form-builder`](https://github.com/Inflowenger/inflow-js/tree/master/packages/plugin-form-builder),
that extends JSON Forms with the `x-inflow-ui` key: a control or layout may carry
a **button** that runs a named **action**, which is how a form calls back into the
plugin while it is open. Controls without `x-inflow-ui` fall through to the
standard renderers untouched, and because it is plain JSON Schema + UI Schema, any
JSON Forms tooling can author or preview a form.

A minimal action form:

```go
schema := `{
  "type": "object",
  "properties": {
    "url":    { "type": "string", "title": "URL", "format": "uri" },
    "method": { "type": "string", "enum": ["GET", "POST", "PUT", "DELETE"] }
  },
  "required": ["url", "method"]
}`

ui := `{
  "type": "VerticalLayout",
  "elements": [
    { "type": "Control", "scope": "#/properties/url" },
    { "type": "Control", "scope": "#/properties/method" }
  ]
}`

p.AddAction(sdkv1.Action{
    Method:         "http.call",
    Title:          "HTTP Call",
    Description:    "Perform an outbound HTTP request",
    Icon:           sdkv1.Icon{Icon: "mdi-web"},
    Form:           sdkv1.FormBuilder{Jsonschema: schema, Jsonui: ui},
    RequestHandler: httpHandler,
})
```

The runtime fetches this form on demand from
`inflow.v1.<PLUGIN_ID>.http.call.@form`. What the user enters becomes the `body`
of the execution request.

## Building the two documents in Go: `formkit`

Written by hand, the schema and the UI schema drift: a property is renamed in one
and not the other, a control keeps pointing at a scope that no longer exists, and
the field silently stops rendering. The optional [`formkit`](../formkit) package
removes that class of bug by generating both from one declaration per field, in
the order the fields are written:

```go
import "github.com/Inflowenger/go-plugin-sdk/formkit"

form := formkit.New("Get issue").Add(
    formkit.Text("issueKey", "Issue key").Required().
        Describe("Issue key or id, e.g. OPS-42").
        Inline(),                                    // messages about the key appear here
    formkit.List("fields", "Fields"),
    formkit.Integer("maxResults", "Max results").Default(50).Between(1, 100),
    formkit.Text("issueSearch", "Search issues").
        Lookup("jira.meta.issue.resolve", "Search"). // the ↻ button
        Into("issueKey").                            // …writes into the key field
        Picks("jira.issue.get"),                     // …or rebuilds this form as a drop-down
).Build()                                            // → sdkv1.FormBuilder
```

Nothing in `sdkv1` depends on it and its output is ordinary JSON Schema + UI
Schema text, so it is adopt-per-form: build one form with it and hand-write the
next, or skip the builder entirely and use only the answer helpers below against
forms you already wrote.

| | |
|---|---|
| Fields | `Text` `TextArea` `Secret` `Integer` `Number` `Bool` `Date` `DateTime` `Enum` `Choice` `List` `ListOf` `Custom` |
| Schema | `.Required()` `.Describe()` `.Default()` `.Format()` `.Min()` `.Max()` `.Between()` `.Set(key, value)` |
| Layout | `Form.Add` `Form.Group` `.Option(key, value)` `.ShowWhen` `.HideWhen` `.EnableWhen` |
| Buttons | `.Lookup(fn, label)` `.Into(field)` `.Picks(method)` `.Send(k, v)` `.Button(pos, icon)` |
| Messages | `.Help()` `.Inline()` `.Says()` |
| Output | `Form.Build()` `Form.Settings(handler)` `Form.Schema()` `Form.UI()` `Form.SchemaMap()` `Form.Validate()` |

`.Set` and `.Option` take any JSON Schema keyword or renderer hint verbatim, and
`Custom` takes a whole property fragment — an unusual field never forces the rest
of the form back to hand-written JSON.

`Build` panics on what would not render (a duplicate or empty property name, a
fragment that will not marshal). Forms are declared at start-up from literals, so
that is a programming error, not a runtime condition; `Form.Validate` returns it
as an `error` for forms assembled from data.

### Answering a form button

The same package carries the two shapes a lookup handler replies with, and both
work against raw schema strings — including forms written before it existed:

```go
// One match: patch the field and say what was found.
return formkit.Success("Issue: %s — %s", key, summary).
    Patch(map[string]any{"issueKey": key})

// Several: re-render the dialog with that field as a drop-down.
return formkit.Choose(action.Form, target, options, formkit.FormData(call),
    formkit.Info("%d issues match — pick one.", len(options)))
```

`Choose` falls back to listing the candidates as text when the form cannot be
rebuilt, because the alternative is a button that appears to do nothing.
`FormData` strips the keys the host adds to the call (`settings`, `value`,
`targetField`, `form`) before the form is echoed back — `settings` above all,
which carries credentials and must never be promoted into data saved onto the
node. `Picker` is `Choose` with the error returned instead of handled;
`Notification` / `Info` / `Success` / `Warning` / `Failure` / `Help` and the
`NotifKey` constant are the message vocabulary, shared by form-time hints and
button answers.

## When the dialog is not a form

> **Requires go-plugin-sdk v0.2.9+** (`FormBuilder.Renderer`, `formkit.RendererFS` / `RendererURL`).

Most dialogs are forms, and everything above builds those with no code involved —
which is the strongest property a plugin UI can have: nothing to execute, diffable
in review, generated from one declaration per field.

Some dialogs are not forms. A query builder, a diff, a connection map, a table of
rows to pick from, anything that has to measure or draw. Expressing those as JSON
Schema means inventing a widget vocabulary for each one and shipping it in the host,
which puts the host on the critical path of every plugin's UI.

So a form may name the **renderer** it wants, and ship JavaScript:

```go
//go:embed ui/dist/query-builder.js
var queryUI embed.FS

form := formkit.New("Run query").
    Add(formkit.TextArea("query", "Query").Required()).
    Renderer(formkit.MustRendererFS(queryUI, "ui/dist/query-builder.js",
        formkit.Framework("vue"),
    )).
    Build()
```

The host runs that module in a sandbox and renders what it describes. On the wire it
is one new optional key on the document you already serve:

```jsonc
{
  "jsonschema": "{...}",
  "jsonui":     "{...}",
  "renderer":   { "type": "remote", "code": "…", "framework": "vue" }
}
```

Omitted — as in every form written before this existed — it reads as `jsonforms` and
nothing changes.

### Note that the form is still built

`Renderer` adds to a form; it does not replace one. The schema is the data contract
the guest writes into, and it is the dialog the host draws when the bundle fails to
load — a blocked CDN, a browser without Workers, a bug in the plugin's own code. Drop
it and a bad deploy makes the node unconfigurable.

### Two sandboxes

| | `remote` (default) | `iframe` (`formkit.Frame()`) |
|---|---|---|
| Where it runs | A Web Worker. No DOM, no cookies, no storage. | A null-origin sandboxed frame. |
| What the user sees | Host nodes the host built from the guest's description. | The frame's own document. |
| Host CSS and theme | Inherited — the nodes *are* host nodes. | Copied in by the host, re-injected on change. |
| Pop-ups, `<select>` | Escape normally. | Clipped at the frame edge. |
| Real layout, canvas | No. | Yes. |

Prefer `remote`. Reach for `Frame()` only when the guest genuinely needs a real
document.

### Delivering the bundle

| Helper | Use when |
|---|---|
| `formkit.MustRendererFS(fsys, name, …)` | The bundle is compiled in with `go:embed`. **The default choice** — nothing to serve, no CORS, no cache, and the UI can never be a different version from the handlers. |
| `formkit.RendererFile(path, …)` | Development, so a rebuilt bundle is picked up without a restart. |
| `formkit.RendererURL(url, …)` + `formkit.IntegrityOf(…)` | The bundle carries a framework runtime and should be cached across calls. |

Options: `Frame()`, `Framework(name)`, `Height(px)`, `Timeout(d)`, `Elements(names…)`,
`Integrity(hash)`, `ExposeSettings()`.

Always ship `Integrity` with a URL. The sandbox bounds what a guest can *do*; it says
nothing about whether the bytes are the ones you built.

### Writing the guest

An ES module with a default export, bundled with everything it needs — a sandbox has
no package resolution:

```js
export default function mount(ctx) {
  const button = ctx.document.createElement('button')
  button.className = 'if-btn'          // the host's class; nothing injected it
  button.textContent = 'Explain plan'
  button.addEventListener('click', async () => {
    const result = await ctx.call('query.explain', { query: ctx.data.query })
    ctx.notify({ severity: 'success', message: result.plan })
  })
  ctx.root.append(button)
}
```

Vue, React, Preact and Svelte all work: hand `ctx.root` to the framework's mount
function.

**Compile** framework guests from your plugin repo (no inflow-js clone):

```sh
npx @inflowenger/ui-compile ./ui
```

See [`@inflowenger/plugin-sandbox`](https://github.com/Inflowenger/inflow-js/tree/master/packages/plugin-sandbox)
for the full `ctx` surface and allow-list;
[plugin-catalog — custom form renderers](https://github.com/Inflowenger/plugin-catalog/blob/main/docs/custom-form-renderers.md)
for the end-to-end Go embed workflow.

### What the guest cannot do

By construction, not by convention: no host DOM, no cookies, no storage, no
navigation, and **no credentials**. `ctx.call` is its only route outward, and the host
attaches the settings profile on the way — a guest uses a token it is never handed.
Leave `ExposeSettings()` off unless the dialog must *display* something from the
profile.

## Settings (onboarding) forms

`RequiredParams` registers a plugin-level settings form plus a handler for when the
user submits it — useful for credentials or config the plugin needs before any
action runs:

```go
p.RequiredParams(&sdkv1.Settings{
    FormBuilder: sdkv1.FormBuilder{
        Jsonschema: settingsSchema,
        Jsonui:     settingsUi,
        SubmitTo:   "_settings.config.submit", // default if left blank
    },
    SubmitHandler: func(r sdkv1.Request) sdkv1.Response {
        // validate / persist the submitted settings
        return sdkv1.Response{Data: map[string]any{"ok": true}}
    },
})
```

The form is served on `inflow.v1.<PLUGIN_ID>.@settings`; submissions are handled on
`inflow.v1.<PLUGIN_ID>.<SubmitTo>` and answered with a `Response`.

`PluginIntro.Settings` is a related, lighter option: a `FormBuilder` attached
directly to the intro, usable as an onboarding stage shown when the plugin is first
added.

## Meta functions

A **meta function** is a lightweight request/reply handler (not a job) that the
front end can call while a form is open — to check that a URL is reachable, to
turn a typed name into the id an API needs, or to fill dependent fields. Register
them with `AddMeta` before `Start()`; each is served on
`inflow.v1.<PLUGIN_ID>.<Method>`:

```go
type Meta struct {
    Method         string
    RequestHandler func(sdkv1.Request) any
}

p.AddMeta(sdkv1.Meta{
    Method:         "my.meta.ping",
    RequestHandler: func(r sdkv1.Request) any { return sdkv1.Response{Data: …} },
})
```

The handler returns `any` and the SDK marshals it **verbatim** — a struct, a map,
or a bare array. It is not forced into the `{data, error}` envelope, and what it
should return depends on who is calling:

| Caller | Return |
|---|---|
| `FormBuilder.SubmitTo` — live validation of a form on submit | `sdkv1.Response` |
| An `x-inflow-ui` button on a control — filling fields in | the **patch object**, e.g. `map[string]any{"projectKey": "OPS"}` |

Unlike an action, a meta function is synchronous request/reply with no job,
progress, or context access.

> **Request shape.** A meta call made from a form arrives **flat** — the form's
> fields, plus `settings` and `value`, at the top level — *not* wrapped in the
> action's `{"_registry":…, "body":{…}}` envelope. `CastRequestTo` therefore
> returns a zero-valued struct here, with no error. Decode tolerantly.

Full contract, including the answer-shape rules and current limits:
[dependent-fields.md](https://github.com/Inflowenger/plugin-catalog/blob/main/docs/dependent-fields.md)
in the plugin catalog.
