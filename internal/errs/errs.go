// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

// Package errs declares the sentinel errors of go-tui. The root package
// re-exports the same values, so errors.Is matches either spelling.
package errs

import (
	"errors"
	"fmt"
)

var (
	ErrBug                 = errors.New("bug")
	ErrUseOther            = errors.New("use other")
	ErrInvalidState        = errors.New("invalid state")
	ErrUnsupportedPlatform = errors.New("unsupported platform")
	ErrWrongWidget         = fmt.Errorf("wrong widget type: %w", ErrBug)
	ErrNoTTY               = errors.New("no tty")
	ErrNoSpace             = errors.New("no space in terminal")
	ErrInvalidOption       = errors.New("invalid option")
	ErrSkip                = errors.New("skip")
	ErrNoItems             = fmt.Errorf("no items: %w", ErrSkip)
	ErrEmptyLazyResult     = fmt.Errorf("empty lazy result: %w", ErrSkip)
)
