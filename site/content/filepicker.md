---
title: "File Picker"
weight: 60
---

Opens an interactive file picker and returns selected path and is implemented on top of [Dropdown](dropdowns.md#dropdown).
Ctrl+C and Ctrl+D interrupt the picker and return an error matching `io.EOF`, so you can check it with `errors.Is(err, io.EOF)`.

Use [`WithRegex`](input.md#withregex) to restrict selectable files by their
full path. Directories remain visible so you can navigate to a matching file.
If filtering leaves a directory empty, the picker returns `ErrSkip` with
the supplied regex message.

```go
path, err := tui.FilePicker(ctx, "Pick config",
	tui.WithRegex(`.*\.ya?ml`, "Choose a YAML file"),
)
```

{{< recorded name="choice/file-picker" title="Browsing directories in the file picker" >}}

## WithOther

[`WithOther(name)`](dropdowns.md#withother) offers an alternative in every
directory, including empty directories. Confirming it returns an empty path and
`ErrUseOther`. A file with the same name remains a separate choice; filesystem
errors still propagate normally.

## WithStartDir

Sets initial directory. Default is current working directory.

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithStartDir("/var/log"),
)
```

## WithExtensions

Filters non-directory entries by extension (case-insensitive).

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithExtensions(".json", ".yaml"),
)
```

## WithIgnoreUp

Hides `..` navigation entry.

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithIgnoreUp(),
)
```

## WithIgnoreDirs

Hides directory entries.

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithIgnoreDirs(),
)
```

## WithShowHidden

Shows dot-files and dot-directories.

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithShowHidden(),
)
```

## WithTemplate

Forwarded to dropdown template configuration. See [WithTemplate](dropdowns.md#withtemplate).

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithTemplate(".Name"),
)
```

## Presentation

`FilePicker` draws with the `FilePicker` slots of the theme, which
inherit from the dropdown and choice slots. See
[Presentation](dropdowns.md#presentation).

```go
th := tui.DefaultTheme()
th.FilePicker.Label = `{{ accent "file:" }} {{ .Label }}`
th.FilePicker.Answer = `{{ success "picked:" }} {{ .Value }}`
if err := tui.SetDefaultTheme(th); err != nil {
	return err
}
path, err := tui.FilePicker(ctx, "Pick file")
```

## WithHideAnswer

Forwarded to dropdown answer visibility. See [WithHideAnswer](dropdowns.md#withhideanswer).

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithHideAnswer(),
)
```

## WithOneReturn

Forwarded to dropdown one-item auto-select behavior. See [WithOneReturn](dropdowns.md#withonereturn).

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithOneReturn(),
)
```

## WithDefault

Forwarded to the dropdown as a match hint (not a pre-filled filter). See [WithDefault](dropdowns.md#withdefault).

```go
path, err := tui.FilePicker(ctx, "Pick file",
	tui.WithDefault("conf"),
)
```

Without a terminal the picker answers at every directory level from the
default, after the extension, hidden and directory filters. A string is an entry
name first and a prefix hint second; an `os.DirEntry` is found by name and kind.
Other types, and missing or ambiguous entries, fail with [`ErrInvalidOption`](options.md#common-errors); a
hint is never taken as a path. A directory continues the walk and only a file is
returned. A directory seen twice is an error, not a loop. Without a default or
[`WithOneReturn`](#withonereturn) the call fails with [`ErrNoTTY`](options.md#common-errors) before listing anything;
filesystem errors are returned.
