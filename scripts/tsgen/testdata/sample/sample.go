// Package sample exercises every rule of the generator.
package sample

import (
	"encoding/json"
	"time"

	"github.com/lcmps/retroxide/scripts/tsgen/testdata/sample/other"
)

// Color is a set of values.
type Color string

const (
	ColorRed  Color = "red"
	ColorBlue Color = "blue"
)

// Untyped constants taken by prefix.
const (
	SizeSmall = "small"
	SizeLarge = "large"
)

// Base is embedded.
type Base struct {
	ID string `json:"id"`
}

// Output is sent by the server.
type Output struct {
	Base
	// Name is documented.
	Name     string          `json:"name"`
	Nick     *string         `json:"nick"`
	Count    int             `json:"count,omitempty"`
	Tags     []string        `json:"tags"`
	Color    string          `json:"color" ts:"Color"`
	Colors   []string        `json:"colors" ts:"Color"`
	Labels   map[string]int  `json:"labels"`
	At       time.Time       `json:"at"`
	Raw      json.RawMessage `json:"raw"`
	Child    *other.Child    `json:"child,omitempty"`
	Size     string          `json:"size" ts:"Size"`
	Hidden   string          `json:"-"`
	internal string
}

// Input is sent by the frontend.
type Input struct {
	Name  string      `json:"name" ts:",required"`
	Note  *string     `json:"note"`
	Child other.Child `json:"child"`
}
