package main

import (
	"os"
	"time"

	"github.com/nfx/go-tui"
)

type Service struct {
	Name     string
	Region   string
	Latency  int
	Uptime   float64
	Errors   float64
	Updated  time.Time
	Internal string
}

func main() {
	service := Service{"auth", "eu-west", 35, 0.9998, 0.0, time.Now().Add(-72 * time.Hour), "w"}

	// Facts prints a single struct as a vertical list of field: value pairs.
	err := tui.Facts(os.Stdout, service, tui.WithSkipColumns("Internal"))
	if err != nil {
		panic(err)
	}
}
