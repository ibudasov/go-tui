---
title: "Dropdowns"
weight: 40
---

All dropdown variants return an error matching `io.EOF` on Ctrl+C or Ctrl+D. Check it with `errors.Is(err, io.EOF)`.

## Dropdown

Selects a value from a typed list. Use this for the common case where you need the selected value.

{{< recorded name="choice/dropdown" title="Selecting a city from a dropdown" >}}

## DropdownIndex

Like [`Dropdown`](#dropdown), but returns the selected index in `[]any`. Use this when you want to keep value lookup separate.

{{< recorded name="choice/dropdown-index" title="Selecting an item and printing its index" >}}

## DropdownKV

Selects from a map and returns both key and value. The map is sorted by key string representation before rendering.

{{< recorded name="choice/dropdown-kv" title="Selecting a key and value from a map" >}}

## DropdownLazy

Streams items progressively via `iter.Seq2`. Use this for large or slow data sources.
A bound prompt backend receives up to 10,000 choices after the finite source finishes;
larger sources return `ErrBug`.
On a terminal, choices appear as they arrive and can be selected early. The
source must stop when its yield function returns `false`. For blocking work
between yields, capture a per-prompt context and cancel it after the call returns:

```go
promptCtx, cancel := context.WithCancel(ctx)
defer cancel()
source := func(yield func(Item, error) bool) {
    for item, err := range fetchItems(promptCtx) {
        if !yield(item, err) { return }
    }
}
selected, err := tui.DropdownLazy(promptCtx, "Item", source)
cancel()
```
{{< recorded name="choice/dropdown-lazy" title="Items appearing progressively in a lazy dropdown" >}}

A slow producer keeps the prompt usable while items arrive:

{{< recorded name="choice/dropdown-lazy-slow" title="A lazy dropdown fed by a slow producer" >}}

## WithOther

`WithOther(name)` adds a final, filterable choice for an alternative action.
When confirmed, the prompt clears and returns [`ErrUseOther`](options.md#common-errors),
without retaining an answer. Ctrl+C and Ctrl+D can also be handled through
`errors.Is(err, io.EOF)`, but adding an alternative to the choices makes it part
of the normal application flow and lets the user choose it explicitly. The
caller decides what to do next:

```go
server, err := tui.Dropdown(ctx, "Server", servers, tui.WithOther("Enter manually"))
if errors.Is(err, tui.ErrUseOther) {
    return tui.Input(ctx, "Server", tui.WithNonEmpty())
}
return server, err
```

A real item with the same label remains distinct. Templates and item details
apply only to real items. Defaults resolve only against real items. An
interactive empty list can show Other; lazy dropdowns add it after successful
producer exhaustion. Without a terminal, only real items can answer
implicitly. `WithOneReturn` counts Other as a choice, and Other always needs
Enter, including when it is the only filter match. The name must not be blank.

## Confirm

Renders a yes/no dropdown and returns `true` for "yes". Ctrl+C and Ctrl+D
produce `io.EOF` internally, which makes `Confirm` and `Confirmf` panic. Use a
dropdown if the caller needs to handle an interrupt as an error.

{{< recorded name="choice/confirm" title="Confirm and Confirmf prompts" >}}

## Confirmf

Formatted variant of [`Confirm`](#confirm).

```go
ok := tui.Confirmf(ctx, "Delete %d files?", 12)
if !ok {
	return nil
}
```

## WithDefault

Sets a match hint, not a pre-filled filter. The dropdown ranks items by similarity to the hint and returns early only when exactly one item matches it as a prefix; the typed filter stays empty. Also useful with [`WithOneReturn`](#withonereturn).

```go
city, err := tui.Dropdown(ctx, "City", cities,
	tui.WithDefault("am"),
)
```

A default can also be a typed value. It is kept as is, never turned into a
label: [`Dropdown[T]`](#dropdown), [`DropdownLazy[T]`](#dropdownlazy) and [`DropdownIndex`](#dropdownindex) take the item,
[`DropdownKV`](#dropdownkv) takes the **key** (a value of the map is not looked up). It must be
assignable to the item type, without conversions, and is compared with `==`, or
with `reflect.DeepEqual` for slices and maps; pointers compare by identity. It
must identify exactly one item: a value that is missing, repeated, a non-nil
function or `NaN` fails with [`ErrInvalidOption`](options.md#common-errors). An untyped `nil` matches a nil
item. Items with identical labels stay distinct. Items may implement `Title() string` to choose their default
display and search label. The dropdown still returns the original item - see [Labels](themes.md#labels)
for the shared resolver's precedence and projection behavior.

```go
type Server struct{ Name, Region string }

srv, err := tui.Dropdown(ctx, "Server", servers,
	tui.WithDefault(Server{"api", "eu"}),
)
key, value, err := tui.DropdownKV(ctx, "Port", ports, tui.WithDefault("https"))
```

With a terminal the typed item is the first row and Enter confirms it. A string
that is not an item keeps working as the hint above.

### Without a terminal

When the output is not a terminal, every dropdown answers from [`WithDefault`](options.md#defaults-without-a-terminal)
without reading input or printing anything, and fails otherwise:

- no default: an error wrapping [`ErrNoTTY`](options.md#common-errors); [`DropdownLazy`](#dropdownlazy) does not start its
  producer;
- a missing, ambiguous or wrongly typed default: [`ErrInvalidOption`](options.md#common-errors);
- a string is first an exact item, so `"a"` selects `"a"` even when `"ab"` exists;
  otherwise it is a word-prefix hint that must match exactly one label;
- with [`WithOneReturn`](#withonereturn), a single item is returned without a default, ahead of any hint.

[`DropdownLazy`](#dropdownlazy) consumes the whole sequence first, so a later duplicate or a late
producer error is not hidden; an empty sequence is [`ErrSkip`](options.md#common-errors).

[`Confirm`](#confirm) keeps its `bool` result and cannot show errors: [`WithDefault(true)`](options.md#defaults-without-a-terminal) or
`"Yes"` returns true, [`WithDefault(false)`](#withdefault) or `"No"` false, and no default, an
invalid default, cancellation, timeout or backend delivery error returns false. Call [`Dropdown`](#dropdown) with `"Yes"` and
`"No"` to see [`ErrNoTTY`](options.md#common-errors).

## WithOneReturn

Returns immediately if exactly one item is available.

```go
city, err := tui.Dropdown(ctx, "City", []string{"Amsterdam"},
	tui.WithOneReturn(),
)
```

## WithHideAnswer

Suppresses go-tui's final answer echo after selection. For a remote prompt, this
cannot hide a message the user already sent in the conversation.

```go
city, err := tui.Dropdown(ctx, "City", cities,
	tui.WithHideAnswer(),
)
```

To hide answers by default, set `HideAnswer` on the [theme](themes.md) component, such as
[`Input`](input.md), [`Number`](number.md), [`Dropdown`](#dropdown), [`Multichoice`](multichoice.md), [`Confirm`](#confirm) or [`FilePicker`](filepicker.md). An
option cannot show an answer that the theme hides, and passwords never keep one.

## WithTemplate

Sets main and active-details templates in one call. Use this to choose the fields an item shows.

{{< recorded name="choice/dropdown-customize" title="A dropdown with a custom focus mark and template" >}}

## Presentation

A dropdown draws through the theme. Set the slots once with
[SetDefaultTheme](themes.md); the same slots serve [`Confirm`](#confirm) and [`FilePicker`](filepicker.md)
unless a family slot overrides them.

| Slot | Payload | Draws |
| --- | --- | --- |
| `Dropdown.Label` | `.Label` | the prompt label |
| `Dropdown.Active` | `.Value`, `.Details`, `.Index` | the focused row |
| `Dropdown.Inactive` | `.Value`, `.Index` | the other rows |
| `Dropdown.Hint` | a list with `.Left`, `.Right` | the key hints, led by the count of hidden items |
| `Dropdown.Answer` | `.Label`, `.Value` | the confirmation line |

```go
th := tui.DefaultTheme()
th.Dropdown.Label = `{{ accent "Select:" }} {{ bold .Label }}`
th.Dropdown.Active = `{{ success .Value }}`
th.Dropdown.Hint = `{{ range . }}{{ .Left }}={{ .Right }} {{ end }}`
th.Dropdown.Answer = `{{ success "selected:" }} {{ .Value }}`
if err := tui.SetDefaultTheme(th); err != nil {
	return err
}
city, err := tui.Dropdown(ctx, "City", cities)
```

`.Value` is the item as projected by [`WithTemplate`](#withtemplate), so a struct item needs a
projection to show its fields.

## Default appearance

A dropdown draws through the installed theme:
the [`Dropdown`](#dropdown) slots, which inherit from `Prompt` and
`Choice`. See [Themes](themes.md) to change it for every widget.

## Label resolution

[`Dropdown`](#dropdown) uses the shared [label resolver](themes.md#labels), including its precedence and projection behavior.
