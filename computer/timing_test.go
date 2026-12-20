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

package computer

import (
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/faiface/pixel/pixelgl"
	vic_ii "github.com/prydin/emu6502/vic-ii"
	"github.com/stretchr/testify/require"
)

type noKeys struct{}

func (noKeys) Pressed(pixelgl.Button) bool { return false }

const halfCyclesPerFrame = vic_ii.PalCycles * 2

func bootC64(t *testing.T) (*Commodore64, *image.RGBA) {
	// ROMs are loaded relative to the root of the project
	wd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(".."))
	defer os.Chdir(wd)

	c64 := &Commodore64{}
	img := image.NewRGBA(image.Rect(0, 0, vic_ii.PalVisibleWidth, vic_ii.PalVisibleHeight))
	require.NoError(t, c64.Init(&vic_ii.ImageRaster{Img: img}, vic_ii.PALDimensions))
	c64.Keyboard.SetProvider(noKeys{})
	c64.Cpu.CrashOnInvalidInst = true
	c64.Cpu.Reset()
	runFrames(c64, 150)
	return c64, img
}

func runFrames(c64 *Commodore64, n int) {
	for i := 0; i < n*halfCyclesPerFrame; i++ {
		c64.Clock()
	}
}

func (c *Commodore64) load(addr uint16, code ...uint8) {
	for i, b := range code {
		c.Bus.WriteByte(addr+uint16(i), b)
	}
}

func savePNG(name string, img image.Image) {
	f, err := os.Create(name)
	if err == nil {
		defer f.Close()
		png.Encode(f, img)
	}
}

func TestRAMUnderROM(t *testing.T) {
	c64, _ := bootC64(t)
	for _, addr := range []uint16{0xa000, 0xbfff, 0xe000} {
		rom := c64.Bus.ReadByte(addr)
		c64.Bus.WriteByte(addr, ^rom)
		require.Equal(t, rom, c64.Bus.ReadByte(addr))
		c64.Bus.WriteByte(0x0001, 0x34)
		require.Equal(t, ^rom, c64.Bus.ReadByte(addr))
		c64.Bus.WriteByte(0x0001, 0x37)
	}
}

// The classic double IRQ stabilizer followed by a bar in the border. This only works if CPU, VIC,
// interrupts and the BA signal agree on every single cycle.
func TestStableRaster(t *testing.T) {
	c64, img := bootC64(t)
	c64.load(0x1000,
		0x78,       // SEI
		0xa9, 0x7f, // LDA #$7F
		0x8d, 0x0d, 0xdc, // STA $DC0D
		0xad, 0x0d, 0xdc, // LDA $DC0D
		0xa9, 0x35, // LDA #$35
		0x85, 0x01, // STA $01
		0xa9, 0x00, // LDA #<IRQ1
		0x8d, 0xfe, 0xff, // STA $FFFE
		0xa9, 0x11, // LDA #>IRQ1
		0x8d, 0xff, 0xff, // STA $FFFF
		0xa9, 0x1b, // LDA #$1B
		0x8d, 0x11, 0xd0, // STA $D011
		0xa9, 100, // LDA #100
		0x8d, 0x12, 0xd0, // STA $D012
		0xa9, 0x01, // LDA #$01
		0x8d, 0x1a, 0xd0, // STA $D01A
		0x8d, 0x19, 0xd0, // STA $D019
		0x58, // CLI
		// Instructions of different lengths to cause as much jitter as possible
		0xee, 0x00, 0x20, // LOOP INC $2000
		0xfe, 0x00, 0x20, // INC $2000,X
		0x24, 0x02, // BIT $02
		0xea,             // NOP
		0x4c, 0x2a, 0x10, // JMP LOOP
	)
	require.Equal(t, uint8(0xee), c64.Bus.ReadByte(0x102a), "Wrong address in JMP")
	c64.load(0x1100,
		0xa9, 0x00, // LDA #<IRQ2
		0x8d, 0xfe, 0xff, // STA $FFFE
		0xa9, 0x12, // LDA #>IRQ2
		0x8d, 0xff, 0xff, // STA $FFFF
		0xee, 0x12, 0xd0, // INC $D012
		0xa9, 0x01, // LDA #$01
		0x8d, 0x19, 0xd0, // STA $D019
		0xba, // TSX
		0x58, // CLI
		0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea,
		0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea, 0xea,
	)
	c64.load(0x1200,
		0x9a,       // TXS
		0xa2, 0x08, // LDX #$08
		0xca,       // DEX
		0xd0, 0xfd, // BNE *-1
		0x24, 0x00, // BIT $00
		0xad, 0x12, 0xd0, // LDA $D012
		0xcd, 0x12, 0xd0, // CMP $D012
		0xf0, 0x00, // BEQ *+2. Takes a cycle more if still on the same line
		0xa2, 0x0a, // LDX #$0A
		0xca,       // DEX
		0xd0, 0xfd, // BNE *-1
		0xee, 0x20, 0xd0, // INC $D020
		0xce, 0x20, 0xd0, // DEC $D020
		0xa9, 0x00, // LDA #<IRQ1
		0x8d, 0xfe, 0xff, // STA $FFFE
		0xa9, 0x11, // LDA #>IRQ1
		0x8d, 0xff, 0xff, // STA $FFFF
		0xa9, 100, // LDA #100
		0x8d, 0x12, 0xd0, // STA $D012
		0xa9, 0x01, // LDA #$01
		0x8d, 0x19, 0xd0, // STA $D019
		0x40, // RTI
	)
	c64.Cpu.SetPC(0x1000)

	// Log the exact position of each change of the border color
	positions := map[int]int{}
	last := c64.Vic.ReadByte(0x20)
	for i := 0; i < 103*halfCyclesPerFrame; i++ {
		c64.Clock()
		if border := c64.Vic.ReadByte(0x20); border != last {
			last = border
			if i > 3*halfCyclesPerFrame {
				positions[int(c64.Vic.GetCycle())]++
			}
		}
	}
	savePNG("stable_raster.png", img)
	require.Lenf(t, positions, 2, "The bar should begin and end at the same cycle in every frame: %v", positions)
	for _, n := range positions {
		require.Equal(t, 100, n)
	}
}
