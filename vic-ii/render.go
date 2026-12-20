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

// Color values 0-15 are actual colors. Anything above refers to a color register and isn't
// translated until the pixel leaves the chip, which is why color changes are visible in the
// middle of a character.
const (
	colBorder      = 0x20
	colBackground0 = 0x21
	colSpriteMC0   = 0x25
	colSpriteMC1   = 0x26
	colSprite0     = 0x27
)

const noColorReg = 0xff

// The leftmost pixel of the 40 column window has this sprite coordinate and is drawn in this cycle
const (
	contentX     = 24
	contentCycle = 17
)

// graphicsData is the result of a g-access along with the c-data belonging to it
type graphicsData struct {
	data  uint8
	cData uint16
}

// renderCycle draws the eight pixels of a cycle. It's done on every cycle regardless if it's
// visible or not, since border flip-flops, sprites and collisions work outside the visible area.
func (v *VicII) renderCycle(localCycle uint16) {
	cycle := docCycle(localCycle)

	// The comparisons made in the beginning of the next cycle are in time for these pixels
	v.checkHorizontalBorder(cycle + 1)

	oldSpriteColl, oldDataColl := v.spriteSpriteColl, v.spriteDataColl
	sprite, pCycle := getSpriteForCycle(localCycle)
	x := (int(cycle)-contentCycle)*8 + contentX
	if x < 0 {
		x += PalCyclesPerLine * 8
	}

	var pixels [8]uint8
	for i := uint16(0); i < 8; i++ {
		v.latchModes(i)
		color, foreground := v.graphicsPixel(i)
		v.latchSprites(i, cycle, sprite, pCycle)
		pixels[i] = v.spritePixel(uint16(x)+i, color, foreground)
	}
	for i := range v.sprites {
		v.sprites[i].xLatch = v.sprites[i].x
	}
	v.scrollXLatch = v.scrollX
	v.drawBorder(&pixels)

	if v.rasterLine >= v.dimensions.FirstVisibleLine && v.rasterLine <= v.dimensions.LastVisibleLine &&
		cycle >= v.dimensions.FirstVisibleCycle && cycle <= PalLastVisibleCycle {
		left := (cycle - v.dimensions.FirstVisibleCycle) * 8
		y := v.rasterLine - v.dimensions.FirstVisibleLine
		for i, p := range pixels {
			v.screen.SetPixel(left+uint16(i), y, C64Colors[v.resolveColor(p, i == 0)])
		}
	}
	v.lateColorReg = noColorReg

	// The first collision since the register was read triggers an interrupt
	if oldSpriteColl == 0 && v.spriteSpriteColl != 0 {
		v.irqSpriteSprite = true
	}
	if oldDataColl == 0 && v.spriteDataColl != 0 {
		v.irqSpriteBg = true
	}
	v.updateIRQ()
}

// checkHorizontalBorder implements the left and right comparisons in vic-ii.txt: 3.9
func (v *VicII) checkHorizontalBorder(cycle uint16) {
	left, right := uint16(18), uint16(56)
	if v.col40 {
		left, right = 17, 57
	}
	// The result is visible after the pixels that are just about to be drawn
	switch cycle {
	case left:
		v.checkBottomBorder()
		v.vBorderFF = v.vBorderPending
		if !v.vBorderFF {
			v.hBorderFF = false
		}
	case right:
		v.hBorderFF = true
	}
}

func (v *VicII) drawBorder(pixels *[8]uint8) {
	// In 38 column mode, the border changes one pixel early
	split := 8
	if !v.col40 {
		split = 7
	}
	if v.borderVisible {
		for i := 0; i < split; i++ {
			pixels[i] = colBorder
		}
	}
	v.borderVisible = v.hBorderFF
	if v.borderVisible {
		for i := split; i < 8; i++ {
			pixels[i] = colBorder
		}
	}
}

// resolveColor translates color registers to actual colors. The first pixel is too early to
// see a color written by the CPU in this cycle.
func (v *VicII) resolveColor(color uint8, first bool) uint8 {
	if color < 0x10 {
		return color
	}
	if first && color == v.lateColorReg {
		return v.lateColor & 0x0f
	}
	return v.colorRegister(color) & 0x0f
}

func (v *VicII) colorRegister(reg uint8) uint8 {
	switch {
	case reg == colBorder:
		return v.borderCol
	case reg < colSpriteMC0:
		return v.backgroundColors[reg-colBackground0]
	case reg == colSpriteMC0:
		return v.spriteMultiClr0
	case reg == colSpriteMC1:
		return v.spriteMultiClr1
	default:
		return v.sprites[reg-colSprite0].color
	}
}

// latchModes makes mode changes visible at the right pixel. Bits in $d011 are switched on
// slightly earlier than they are switched off.
func (v *VicII) latchModes(pixel uint16) {
	switch pixel {
	case 4:
		v.mcmLatch = v.multiColor
		v.ecmLatch = v.ecmLatch || v.extendedClr
		v.bmmLatch = v.bmmLatch || v.bitmapMode
	case 6:
		v.ecmLatch = v.ecmLatch && v.extendedClr
		v.bmmLatch = v.bmmLatch && v.bitmapMode
	case 7:
		if v.mcmLatch && !v.mcmShift {
			v.mcFF = false
		}
		v.mcmShift = v.mcmLatch
	}
}

// graphicsPixel runs the graphics data sequencer for one pixel. Returns the color and whether
// it's a foreground pixel.
func (v *VicII) graphicsPixel(pixel uint16) (uint8, bool) {
	if pixel == v.scrollXLatch {
		v.sequencer = v.gfxPipe.data
		v.cData = v.gfxPipe.cData
		v.mcFF = true
	}
	charColor := uint8(v.cData>>8) & 0x0f

	if v.mcmShift && (v.bmmLatch || charColor&0x08 != 0) {
		if v.mcFF {
			v.pixelBits = v.sequencer >> 6
		}
	} else if v.sequencer&0x80 != 0 {
		v.pixelBits = 3
	} else {
		v.pixelBits = 0
	}
	v.sequencer <<= 1
	v.mcFF = !v.mcFF
	foreground := v.pixelBits&0x02 != 0

	// vic-ii.txt: 3.7.3
	color := uint8(0)
	switch {
	case v.ecmLatch && (v.bmmLatch || v.mcmLatch):
		// Invalid modes are black, but still have foreground pixels
	case v.bmmLatch && v.mcmLatch:
		switch v.pixelBits {
		case 0:
			color = colBackground0
		case 1:
			color = uint8(v.cData>>4) & 0x0f
		case 2:
			color = uint8(v.cData) & 0x0f
		case 3:
			color = charColor
		}
	case v.bmmLatch:
		color = uint8(v.cData) & 0x0f
		if foreground {
			color = uint8(v.cData>>4) & 0x0f
		}
	case v.mcmLatch:
		color = colBackground0 + v.pixelBits
		if v.pixelBits == 3 {
			color = charColor & 0x07
		}
	case foreground:
		color = charColor
	case v.ecmLatch:
		color = colBackground0 + uint8(v.cData>>6)&0x03
	default:
		color = colBackground0
	}
	return color, foreground
}

// latchSprites updates the inputs to the sprite data sequencers at the right pixel
func (v *VicII) latchSprites(pixel uint16, cycle uint16, sprite uint16, pCycle bool) {
	switch pixel {
	case 2:
		if sprite != 0xff && !pCycle {
			v.sprites[sprite].active = false
		}
	case 3:
		if sprite != 0xff && pCycle {
			v.sprites[sprite].halted = true // The shift register can't run while it's being loaded
		}
	case 4:
		if cycle == 58 {
			for i := range v.sprites {
				v.sprites[i].pending = v.sprites[i].displayEnabled
			}
		}
		if sprite != 0xff && !pCycle {
			v.sprites[sprite].sequencer = v.sprites[sprite].data
		}
	case 6:
		for i := range v.sprites {
			s := &v.sprites[i]
			s.priorityLatch = s.hasPriority
			s.expandXLatch = s.expandedX
		}
	case 7:
		for i := range v.sprites {
			s := &v.sprites[i]
			if s.multicolor != s.multicolorLatch {
				s.mcFF = false
				s.multicolorLatch = s.multicolor
			}
		}
		if sprite != 0xff && !pCycle {
			v.sprites[sprite].halted = false
		}
	}
}

// spritePixel runs all sprite data sequencers for one pixel and combines the result with the graphics
func (v *VicII) spritePixel(x uint16, color uint8, foreground bool) uint8 {
	visible := uint8(0)
	top := 0
	for i := 7; i >= 0; i-- {
		s := &v.sprites[i]
		if !s.active {
			if !s.pending || s.halted || s.xLatch != x {
				continue
			}
			s.active = true
			s.expandXFF = true
			s.mcFF = true
		}
		if s.sequencer == 0 && s.pixelBits == 0 {
			s.active = false
			continue
		}
		if !s.halted {
			s.shift()
		}
		if s.pixelBits != 0 {
			visible |= 1 << uint(i)
			top = i
		}
	}
	if visible == 0 {
		return color
	}
	if visible&(visible-1) != 0 {
		v.spriteSpriteColl |= visible
	}
	if foreground {
		v.spriteDataColl |= visible
	}

	// The highest priority sprite alone decides if the foreground covers the sprites
	if foreground && !v.sprites[top].priorityLatch {
		return color
	}
	switch v.sprites[top].pixelBits {
	case 1:
		return colSpriteMC0
	case 3:
		return colSpriteMC1
	default:
		return colSprite0 + uint8(top)
	}
}

// shift moves the sprite sequencer one pixel forward. Standard mode pixels are treated as
// multicolor bit pattern 10, since they use the same color.
func (s *Sprite) shift() {
	if s.expandXFF {
		if !s.multicolorLatch {
			s.pixelBits = uint8(s.sequencer>>23) & 0x01 << 1
		} else {
			if s.mcFF {
				s.pixelBits = uint8(s.sequencer>>22) & 0x03
			}
			s.mcFF = !s.mcFF
		}
		s.sequencer = s.sequencer << 1 & 0xffffff
	}
	s.expandXFF = !s.expandXFF || !s.expandXLatch
}
