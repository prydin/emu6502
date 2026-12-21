/*
 * Copyright (c) 2021 Pontus Rydin
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy of this
 * software and associated documentation files (the "Software"), to deal in the Software
 * without restriction, including without limitation the rights to use, copy, modify, merge,
 * publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons
 * to whom the Software is furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all copies or
 * substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL
 * THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR
 * OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,
 * ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
 * OTHER DEALINGS IN THE SOFTWARE.
 */

package main

import (
	"flag"
	"github.com/beevik/go6502/asm"
	"github.com/faiface/pixel"
	"github.com/faiface/pixel/pixelgl"
	"github.com/prydin/emu6502/audio"
	"github.com/prydin/emu6502/computer"
	"github.com/prydin/emu6502/disk"
	"github.com/prydin/emu6502/screen"
	"github.com/prydin/emu6502/sid"
	vic_ii "github.com/prydin/emu6502/vic-ii"
	"image"
	"log"
	"os"
	"runtime/pprof"
	"strings"
	"time"
)

var cpuprofile = flag.String("cpuprofile", "", "write cpu profile to file")
var loadasm = flag.String("loadasm", "", "load assembly language file")
var sidModel = flag.Int("sid", 6581, "SID model. 6581 or 8580")
var tapeFile = flag.String("tapefile", "", "tape image to insert (TAP, T64 or PRG), or a folder with images")
var tapeMode = flag.String("tapemode", "fast", "how to load from tape. \"fast\" is nearly instant, \"native\" is as slow as the real thing")
var mute = flag.Bool("mute", false, "turn off sound")
var diskFiles fileList

func init() {
	flag.Var(&diskFiles, "disk", "disk image (D64) to put in a 1541 drive. Repeat it to give several, then press F12 to change disks")
}

// fileList is a flag that can be given more than once
type fileList []string

func (f *fileList) String() string {
	return strings.Join(*f, ", ")
}

func (f *fileList) Set(s string) error {
	*f = append(*f, s)
	return nil
}

var PalFPS = 50.125
var PalFrameTime = time.Duration((1 / PalFPS) * 1e9)

// If we're further behind than this, e.g. after the computer was suspended, we don't try to catch up
const maxCatchUp = 100 * time.Millisecond

func main() {
	flag.Parse()
	if *sidModel != 6581 && *sidModel != 8580 {
		log.Fatalf("Unknown SID model: %d", *sidModel)
	}
	if *tapeMode != "fast" && *tapeMode != "native" {
		log.Fatalf("Unknown tape mode: %s", *tapeMode)
	}
	if *cpuprofile != "" {
		f, err := os.Create(*cpuprofile)
		if err != nil {
			log.Fatal(err)
		}
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}

	var code *asm.Assembly
	var sourceMap *asm.SourceMap
	if *loadasm != "" {
		in, err := os.Open(*loadasm)
		if err != nil {
			panic(err)
		}
		code, sourceMap, err = asm.Assemble(in, *loadasm, os.Stderr, 0)
		for _, parseErr := range code.Errors {
			println(parseErr)
		}
		if err != nil {
			panic(err)
		}
	}

	pixelgl.Run(func() {
		c64 := computer.Commodore64{}
		cfg := pixelgl.WindowConfig{
			Title:     "Gommodore64",
			Bounds:    pixel.R(0, 0, 1024, 768),
			VSync:     true,
			Resizable: true,
		}
		win, err := pixelgl.NewWindow(cfg)
		if err != nil {
			panic(err)
		}
		win.SetSmooth(true) // Gives a nice blurry retro look!
		scr := screen.New(win, image.Rectangle{
			Min: image.Point{},
			Max: image.Point{vic_ii.PalVisibleWidth, vic_ii.PalVisibleHeight},
		})

		c64.Cpu.CrashOnInvalidInst = true // TODO: Make configurable
		c64.Init(scr, vic_ii.PALDimensions)
		c64.Keyboard.SetProvider(win)
		if *sidModel == 8580 {
			c64.Sid.SetChipType(sid.MOS8580)
		}
		c64.Tape.Fast = *tapeMode == "fast"
		if *tapeFile != "" {
			if err := c64.Tape.InsertFile(*tapeFile); err != nil {
				log.Fatalf("Could not insert tape: %s", err)
			}
		}
		buttons := tapeButtons{deck: &c64.Tape}
		drive := diskButton{win: win}
		if len(diskFiles) > 0 {
			for _, f := range diskFiles {
				image, err := disk.Load(f)
				if err != nil {
					log.Fatalf("Could not load disk: %s", err)
				}
				drive.disks = append(drive.disks, image)
			}
			if err := c64.AttachDrive(); err != nil {
				log.Fatalf("Could not attach the disk drive: %s", err)
			}
			drive.c64 = &c64
			c64.Drive.Insert(drive.disks[0])
		}
		var player *audio.Player
		if !*mute {
			if player, err = audio.Open(); err != nil {
				log.Printf("Running without sound: %s", err)
				player = nil
			} else {
				defer player.Close()
				c64.Sid.SetOutput(player, sid.PalClock, audio.SampleRate)
			}
		}
		//c64.cpu.Trace = true
		c64.Cpu.Reset()

		var nextFrame time.Time
		n := 0
		for {
			if c64.Vic.IsVSynch() {
				now := time.Now()
				// Follow a fixed schedule rather than measuring from the end of the last frame. Otherwise,
				// every little delay adds up, we run too slowly and the sound buffer runs dry.
				nextFrame = nextFrame.Add(PalFrameTime)
				if now.Sub(nextFrame) > maxCatchUp {
					nextFrame = now
				}

				// Sleeping precision is too low, so we spin instead
				for time.Now().Before(nextFrame) {
					// Do nothing
				}

				buttons.poll(win)
				drive.poll()

				// The sound card has its own idea of time. Follow it by changing the pitch by a fraction
				// of a percent depending on how full the sound buffer is.
				if player != nil {
					c64.Sid.AdjustRate(1 + (0.5-player.Fill())*0.01)
				}
			}
			c64.Clock()
			if code != nil && n > 10000000 {
				for i := uint16(0); i < uint16(sourceMap.Size); i++ {
					c64.Bus.WriteByte(i+sourceMap.Origin, code.Code[i])
				}
				code = nil
			}
			if n%1000000 == 0 {
				if win.Closed() {
					break
				}
			}
			n++
		}
	})
}

// diskButton changes disks when F12 is pressed and shows the drive's activity light in the title
type diskButton struct {
	win     *pixelgl.Window
	c64     *computer.Commodore64
	disks   []*disk.D64
	current int
	down    bool
	led     bool
}

func (b *diskButton) poll() {
	if b.c64 == nil {
		return
	}
	pressed := b.win.Pressed(pixelgl.KeyF12)
	if pressed && !b.down && len(b.disks) > 1 {
		b.current = (b.current + 1) % len(b.disks)
		b.c64.Drive.Insert(b.disks[b.current])
		log.Printf("Disk: %s", b.disks[b.current].Name)
	}
	b.down = pressed
	if led := b.c64.Drive.LED(); led != b.led {
		b.led = led
		title := "Gommodore64"
		if led {
			title += " ●"
		}
		b.win.SetTitle(title)
	}
}

// tapeButtons lets the user control the tape drive from the keyboard
type tapeButtons struct {
	deck *computer.TapeDeck
	down bool
}

func (b *tapeButtons) poll(win *pixelgl.Window) {
	play, stop, rewind := win.Pressed(pixelgl.KeyF9), win.Pressed(pixelgl.KeyF10), win.Pressed(pixelgl.KeyF11)
	wasDown := b.down
	b.down = play || stop || rewind
	if wasDown || !b.down || b.deck.Tape() == nil {
		return
	}
	switch {
	case play:
		b.deck.Play()
		log.Print("Tape: Play")
	case stop:
		b.deck.Stop()
		log.Print("Tape: Stop")
	case rewind:
		b.deck.Rewind()
		log.Print("Tape: Rewind")
	}
}
