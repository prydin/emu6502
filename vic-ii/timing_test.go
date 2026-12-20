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

package vic_ii

import (
	"image/color"
	"testing"

	"github.com/prydin/emu6502/core"
	"github.com/stretchr/testify/require"
)

// probe is clocked as if it was the CPU and records what the VIC is doing
type probe struct {
	f func()
}

func (p *probe) Clock() { p.f() }

type testVic struct {
	*VicII
	cpuBus *core.Bus
	ram    *core.RAM
	pixels [PalVisibleHeight][PalVisibleWidth]color.RGBA
	// Called in the CPU's slot of each cycle, with cycles numbered 1-63
	onCycle func(line, cycle uint16)
}

func (tv *testVic) SetPixel(x, y uint16, c color.RGBA) { tv.pixels[y][x] = c }
func (tv *testVic) Flip()                              {}

func newTestVic() *testVic {
	tv := &testVic{VicII: &VicII{}, cpuBus: &core.Bus{}, ram: &core.RAM{Bytes: make([]uint8, 0x10000)}}
	videoBus := &core.Bus{}
	videoBus.Connect(tv.ram, 0x0000, 0xffff)
	tv.Init(videoBus, tv.cpuBus, core.MakeRAM(1024), tv, PALDimensions)
	tv.cpuBus.ConnectClockablePh1(&probe{func() {
		if tv.onCycle != nil {
			tv.onCycle(tv.rasterLine, docCycle(tv.cycle%PalCyclesPerLine))
		}
	}})
	tv.WriteByte(REG_CTRL1, 0x1b)
	tv.WriteByte(REG_CTRL2, 0xc8)
	tv.WriteByte(REG_MEMPTR, 0x18) // Screen at $0400, character set or bitmap at $2000
	tv.WriteByte(REG_BORDER, 14)
	tv.WriteByte(REG_BG0, 6)
	return tv
}

func (tv *testVic) runFrames(n int) {
	for i := 0; i < n*PalCycles*2; i++ {
		tv.Clock()
	}
}

// Runs one frame and returns the cycles on each line during which the CPU was held back
func (tv *testVic) stolenCycles() map[uint16][]uint16 {
	stolen := map[uint16][]uint16{}
	tv.onCycle = func(line, cycle uint16) {
		if !tv.cpuBus.RDY.Get() {
			stolen[line] = append(stolen[line], cycle)
		}
	}
	tv.runFrames(1)
	tv.onCycle = nil
	return stolen
}

func cycles(from, to uint16) (r []uint16) {
	for c := from; c <= to; c++ {
		r = append(r, c)
	}
	return
}

// Sprite coordinates of a visible pixel
func (tv *testVic) at(x, line int) color.RGBA {
	return tv.pixels[line-PalFirstVisibleLine][x-contentX+PalLeftBorderWidth40Cols]
}

func TestBadLinesStealCycles(t *testing.T) {
	for scrollY := uint16(0); scrollY < 8; scrollY++ {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL1, 0x18|uint8(scrollY))
		tv.runFrames(1)
		stolen := tv.stolenCycles()
		require.Len(t, stolen, 25)
		for line := 0x30 + scrollY; line <= 0xf7; line += 8 {
			require.Equal(t, cycles(12, 54), stolen[line], "Line %d", line)
		}
	}
}

func TestNoBadLinesWithoutDEN(t *testing.T) {
	tv := newTestVic()
	tv.WriteByte(REG_CTRL1, 0x0b)
	tv.runFrames(1)
	require.Empty(t, tv.stolenCycles())
}

func TestSpritesStealCycles(t *testing.T) {
	expected := map[int][][2]uint16{ // Cycles on the line where DMA starts and on the next one
		0: {{55, 59}, {1, 0}},
		1: {{57, 61}, {1, 0}},
		2: {{59, 63}, {1, 0}},
		3: {{61, 63}, {1, 2}},
		4: {{63, 63}, {1, 4}},
		5: {{64, 63}, {2, 6}},
		6: {{64, 63}, {4, 8}},
		7: {{64, 63}, {6, 10}},
	}
	for i := 0; i < 8; i++ {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL1, 0x0b) // No bad lines
		tv.WriteByte(REG_SPRITE_ENABLE, 1<<uint(i))
		tv.WriteByte(uint16(i*2+1), 100)
		tv.runFrames(1)
		stolen := tv.stolenCycles()
		n := 0
		for _, c := range stolen {
			n += len(c)
		}
		require.Equalf(t, 21*5, n, "Sprite %d", i)
		require.Equalf(t, cycles(expected[i][0][0], expected[i][0][1]), stolen[100], "Sprite %d", i)
		next := cycles(expected[i][1][0], expected[i][1][1])
		require.Equalf(t, next, stolen[121][:len(next)], "Sprite %d", i)
	}

	// All of them at once
	tv := newTestVic()
	tv.WriteByte(REG_CTRL1, 0x0b)
	tv.WriteByte(REG_SPRITE_ENABLE, 0xff)
	for i := uint16(0); i < 8; i++ {
		tv.WriteByte(i*2+1, 100)
	}
	tv.runFrames(1)
	require.Equal(t, append(cycles(1, 10), cycles(55, 63)...), tv.stolenCycles()[110])
}

func TestSpriteDMAInBorder(t *testing.T) {
	for _, y := range []uint8{0, 30, 46, 251, 253} {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL1, 0x0b)
		tv.WriteByte(REG_SPRITE_ENABLE, 1)
		tv.WriteByte(REG_M0Y, y)
		tv.runFrames(1)
		n := 0
		for _, c := range tv.stolenCycles() {
			n += len(c)
		}
		want := 21 * 5
		if int(y)+256 < PalScreenHeight {
			want *= 2 // Only eight bits are compared, so it appears twice
		}
		require.Equalf(t, want, n, "y=%d", y)
	}
}

func TestSpriteYExpansion(t *testing.T) {
	tv := newTestVic()
	tv.WriteByte(REG_CTRL1, 0x0b)
	tv.WriteByte(REG_SPRITE_ENABLE, 1)
	tv.WriteByte(REG_MY_EXP, 1)
	tv.WriteByte(REG_M0Y, 100)
	tv.runFrames(1)
	require.Len(t, tv.stolenCycles(), 42)
}

func TestRasterInterrupt(t *testing.T) {
	for _, line := range []uint16{0, 1, 100, 255, 256, 311} {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL1, 0x1b|uint8(line>>8)<<7)
		tv.WriteByte(REG_RASTER_CNT, uint8(line))
		tv.WriteByte(REG_IRQ_ENABLE, IRQ_RASTER)
		tv.runFrames(1)
		tv.WriteByte(REG_IRQ, 0xff)
		var hits [][2]uint16
		tv.onCycle = func(line, cycle uint16) {
			if !tv.cpuBus.NotIRQ.Get() {
				hits = append(hits, [2]uint16{line, cycle})
				tv.WriteByte(REG_IRQ, IRQ_RASTER)
			}
		}
		tv.runFrames(1)
		cycle := uint16(1)
		if line == 0 {
			cycle = 2
		}
		require.Equal(t, [][2]uint16{{line, cycle}}, hits)
		require.True(t, tv.cpuBus.NotIRQ.Get())
	}
}

func TestRasterInterruptByWritingCompareRegister(t *testing.T) {
	tv := newTestVic()
	tv.WriteByte(REG_RASTER_CNT, 10)
	tv.runFrames(1)
	tv.WriteByte(REG_IRQ, 0xff)
	tv.onCycle = func(line, cycle uint16) {
		if line == 5 && cycle == 30 {
			require.Equal(t, uint8(0), tv.ReadByte(REG_IRQ)&IRQ_RASTER)
			tv.WriteByte(REG_RASTER_CNT, 5)
		}
		if line == 5 && cycle == 31 {
			// Latched even though it isn't enabled
			require.Equal(t, uint8(IRQ_RASTER), tv.ReadByte(REG_IRQ)&0x8f)
		}
	}
	tv.runFrames(1)
}

// Marks the first character of each row with its row number, then returns the address
// used for the first g-access on a line
func (tv *testVic) rowsShown() map[uint16]uint16 {
	rows := map[uint16]uint16{}
	tv.onCycle = func(line, cycle uint16) {
		if cycle == 15 && tv.displayState {
			rows[line] = tv.vc
		}
	}
	tv.runFrames(1)
	tv.onCycle = nil
	return rows
}

func TestVerticalScrollShowsFirstRow(t *testing.T) {
	for _, rsel := range []uint8{0x00, 0x08} {
		for scrollY := uint8(0); scrollY < 8; scrollY++ {
			tv := newTestVic()
			tv.WriteByte(REG_CTRL1, 0x10|rsel|scrollY)
			tv.runFrames(2)
			rows := tv.rowsShown()
			require.Len(t, rows, 200)
			for i := uint16(0); i < 200; i++ {
				require.Equal(t, i/8*40, rows[0x30+uint16(scrollY)+i])
			}
		}
	}
}

func TestFLD(t *testing.T) {
	tv := newTestVic()
	tv.runFrames(1)
	rows := map[uint16]uint16{}
	tv.onCycle = func(line, cycle uint16) {
		if cycle == 5 && line > 51 && line < 99 {
			tv.WriteByte(REG_CTRL1, 0x18|uint8(line-1)&0x07) // Stay one step behind
		}
		if cycle == 5 && line == 99 {
			tv.WriteByte(REG_CTRL1, 0x1b)
		}
		if cycle == 15 && tv.displayState {
			rows[line] = tv.vc
		}
	}
	tv.runFrames(1)
	require.Equal(t, uint16(0), rows[58])
	for line := uint16(59); line < 99; line++ {
		require.NotContains(t, rows, line)
	}
	require.Equal(t, uint16(40), rows[99], "Second row should have been pushed down")
}

func TestLinecrunch(t *testing.T) {
	tv := newTestVic()
	tv.runFrames(1)
	var vcBase uint16
	tv.onCycle = func(line, cycle uint16) {
		// Abort the bad line on line 59 before cycle 14. RC is 7 and stays that way.
		if line == 58 && cycle == 60 {
			tv.rc = 7
		}
		if line == 59 && cycle == 12 {
			tv.WriteByte(REG_CTRL1, 0x1c)
		}
		if line == 59 && cycle == 60 {
			vcBase = tv.vcBase
		}
	}
	tv.runFrames(1)
	require.Equal(t, uint16(80), vcBase, "The row should have been reduced to a single line")
}

func TestDMADelay(t *testing.T) {
	tv := newTestVic()
	for i := 0; i < 1000; i++ {
		tv.ram.Bytes[0x0400+i] = uint8(i%40) + 1
	}
	tv.WriteByte(REG_CTRL1, 0x1c) // No bad line on line 51
	tv.runFrames(1)
	delay := uint16(10)
	tv.onCycle = func(line, cycle uint16) {
		if line == 51 && cycle == 14+delay {
			tv.WriteByte(REG_CTRL1, 0x1b)
		}
		if line == 51 && cycle == 60 {
			// BA goes low in the cycle after the write. Three c-accesses are too early.
			require.Equal(t, []uint16{0xfff, 0xfff, 0xfff, 4, 5}, tv.cBuf[0:5])
		}
		if line == 59 && cycle == 15 {
			require.Equal(t, 40-delay, tv.vc)
			tv.WriteByte(REG_CTRL1, 0x1b)
		}
		if line == 200 {
			tv.WriteByte(REG_CTRL1, 0x1c)
		}
	}
	tv.runFrames(1)
}

func TestWindowPosition(t *testing.T) {
	border, background := C64Colors[14], C64Colors[6]
	for _, tc := range []struct {
		ctrl1, ctrl2             uint8
		left, right, top, bottom int
	}{
		{0x1b, 0xc8, 24, 343, 51, 250},
		{0x13, 0xc0, 31, 334, 55, 246},
	} {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL1, tc.ctrl1)
		tv.WriteByte(REG_CTRL2, tc.ctrl2)
		tv.runFrames(2)
		for line := PalFirstVisibleLine; line <= PalLastVisibleLine; line++ {
			for x := contentX - PalLeftBorderWidth40Cols; x < contentX+320+PalRightBorderWidth40Cols; x++ {
				want := border
				if x >= tc.left && x <= tc.right && line >= tc.top && line <= tc.bottom {
					want = background
				}
				if tv.at(x, line) != want {
					t.Fatalf("Wrong color at %d, %d", x, line)
				}
			}
		}
	}
}

// Graphics, sprites and registers must all agree on which line and column we're at
func TestGraphicsAndSpriteAlignment(t *testing.T) {
	for scrollX := 0; scrollX < 8; scrollX++ {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL2, 0xc8|uint8(scrollX))
		// First character has a single pixel in its upper left corner
		tv.ram.Bytes[0x0400] = 1
		tv.ram.Bytes[0x2008] = 0x80
		tv.colorRam.WriteByte(0, 1)
		// So has the sprite
		tv.ram.Bytes[0x07f8] = 0x3000 >> 6
		tv.ram.Bytes[0x3000] = 0x80
		tv.WriteByte(REG_SPRITE_ENABLE, 1)
		tv.WriteByte(REG_SPRITE_COL0, 2)
		tv.WriteByte(REG_M0X, 24)
		tv.WriteByte(REG_M0Y, 50)
		tv.runFrames(2)
		require.Equal(t, C64Colors[2], tv.at(24, 51))
		if scrollX > 0 {
			require.Equal(t, uint8(0), tv.spriteDataColl)
			require.Equal(t, C64Colors[1], tv.at(24+scrollX, 51))
		} else {
			require.Equal(t, uint8(1), tv.spriteDataColl, "The pixels should have collided")
			tv.WriteByte(REG_SPRITE_PRIO, 1)
			tv.runFrames(1)
			require.Equal(t, C64Colors[1], tv.at(24, 51), "Sprite should be behind")
		}
		n := 0
		for line := 51; line < 251; line++ {
			for x := 24; x < 344; x++ {
				if tv.at(x, line) != C64Colors[6] {
					n++
				}
			}
		}
		if scrollX > 0 {
			require.Equal(t, 2, n)
		} else {
			require.Equal(t, 1, n)
		}
	}
}

func TestSpriteShapes(t *testing.T) {
	width := func(expand, multi uint8, x uint8, gfxMulti uint8) (n int) {
		tv := newTestVic()
		tv.WriteByte(REG_CTRL2, 0xc8|gfxMulti)
		tv.ram.Bytes[0x07f8] = 0x3000 >> 6
		for i := 0; i < 63; i++ {
			tv.ram.Bytes[0x3000+i] = 0xaa
		}
		tv.WriteByte(REG_SPRITE_ENABLE, 1)
		tv.WriteByte(REG_SPRITE_COL0, 2)
		tv.WriteByte(REG_MX_EXP, expand)
		tv.WriteByte(REG_SPRITE_MULTICLR, multi)
		tv.WriteByte(REG_M0X, x)
		tv.WriteByte(REG_M0Y, 100)
		tv.runFrames(2)
		for px := 24; px < 344; px++ {
			if tv.at(px, 121) == C64Colors[2] {
				n++
			}
			require.NotEqual(t, C64Colors[2], tv.at(px, 100))
			require.NotEqual(t, C64Colors[2], tv.at(px, 122))
		}
		return
	}
	for _, x := range []uint8{100, 101, 103} {
		for _, gfxMulti := range []uint8{0, CR2_MULTICOLOR} {
			require.Equal(t, 12, width(0, 0, x, gfxMulti))
			require.Equal(t, 24, width(1, 0, x, gfxMulti))
			require.Equal(t, 24, width(0, 1, x, gfxMulti))
			require.Equal(t, 48, width(1, 1, x, gfxMulti))
		}
	}
}

func TestOpenSideBorder(t *testing.T) {
	tv := newTestVic()
	tv.ram.Bytes[0x3fff] = 0x00
	tv.onCycle = func(line, cycle uint16) {
		if line == 100 && cycle == 55 {
			tv.WriteByte(REG_CTRL2, 0xc8)
		}
		if line == 100 && cycle == 56 {
			tv.WriteByte(REG_CTRL2, 0xc0)
		}
		if line == 100 && cycle == 58 {
			tv.WriteByte(REG_CTRL2, 0xc8)
		}
	}
	tv.runFrames(2)
	require.Equal(t, C64Colors[6], tv.at(350, 100), "Right border should be open")
	require.Equal(t, C64Colors[6], tv.at(20, 101), "...and the left one on the next line")
	require.Equal(t, C64Colors[14], tv.at(350, 101))
	require.Equal(t, C64Colors[14], tv.at(350, 99))
}

func TestOpenLowerBorder(t *testing.T) {
	tv := newTestVic()
	tv.ram.Bytes[0x3fff] = 0xff
	tv.onCycle = func(line, cycle uint16) {
		if cycle == 20 {
			switch line {
			case 249:
				tv.WriteByte(REG_CTRL1, 0x13)
			case 255:
				tv.WriteByte(REG_CTRL1, 0x1b)
			}
		}
	}
	tv.runFrames(2)
	require.Equal(t, C64Colors[0], tv.at(100, 270), "Idle graphics should be visible")
	require.Equal(t, C64Colors[14], tv.at(20, 270))
}

func TestColorSplitPosition(t *testing.T) {
	tv := newTestVic()
	tv.onCycle = func(line, cycle uint16) {
		if line == 100 && cycle == 30 {
			tv.WriteByte(REG_BG0, 5)
		}
		if line == 101 && cycle == 1 {
			tv.WriteByte(REG_BG0, 6)
		}
	}
	tv.runFrames(2)
	x := (30-contentCycle)*8 + contentX
	require.Equal(t, C64Colors[6], tv.at(x, 100))
	require.Equal(t, C64Colors[5], tv.at(x+1, 100))
	require.Equal(t, C64Colors[6], tv.at(x+1, 99))
	require.Equal(t, C64Colors[6], tv.at(x+1, 101))
}

func TestMulticolorBitmapColors(t *testing.T) {
	tv := newTestVic()
	tv.WriteByte(REG_CTRL1, 0x3b)
	tv.WriteByte(REG_CTRL2, 0xd8)
	tv.ram.Bytes[0x2000] = 0x1b // 00 01 10 11
	tv.ram.Bytes[0x0400] = 0x23
	tv.colorRam.WriteByte(0, 4)
	tv.runFrames(2)
	for i, want := range []int{6, 6, 2, 2, 3, 3, 4, 4} {
		require.Equal(t, C64Colors[want], tv.at(24+i, 51))
	}
}

func TestVideoBank(t *testing.T) {
	tv := newTestVic()
	tv.ram.Bytes[0xc400] = 1
	tv.ram.Bytes[0xe008] = 0xff
	tv.colorRam.WriteByte(0, 1)
	tv.runFrames(2)
	require.Equal(t, C64Colors[6], tv.at(24, 51))
	tv.SetBank(3)
	tv.runFrames(1)
	require.Equal(t, C64Colors[1], tv.at(24, 51))
}
