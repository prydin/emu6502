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

// Cycles are numbered 1-63 within a line as in vic-ii.txt. The cycle counter of the frame runs
// from 0, where 0 corresponds to cycle 63 of the last line of the previous frame.
//
// Each cycle is processed in this order:
//
//  Phase 1: - g-access, p-access or the middle s-access, using the state left by the last cycle
//           - Counters, flip-flops, bad line detection, interrupts and BA
//           - c-access. (Really done in phase 2, but nothing can change its outcome after this)
//           - The CPU does its bus access
//  Phase 2: - First or last s-access
//           - Eight pixels are drawn
//
// Since the CPU access comes after the VIC logic, a register written in cycle n affects the logic
// in cycle n+1, but may affect pixels drawn in cycle n.

const (
	firstDMALine = 0x30 // First line that can be a bad line
	lastDMALine  = 0xf7 // Last line that can be a bad line

	// BA goes low three cycles before the bus is needed
	baLeadTime = 3
)

// The sprites needing BA to be low for each cycle: From three cycles before the p-access until
// the end of the last s-access, one cycle after the p-access.
var spriteBAMask = func() (mask [PalCyclesPerLine + 1]uint8) {
	for localCycle := uint16(0); localCycle < PalCyclesPerLine; localCycle++ {
		if sprite, pCycle := getSpriteForCycle(localCycle); pCycle {
			for offset := 0; offset < baLeadTime+2; offset++ {
				c := (int(localCycle) - baLeadTime + offset + PalCyclesPerLine) % PalCyclesPerLine
				mask[docCycle(uint16(c))] |= 1 << sprite
			}
		}
	}
	return
}()

// docCycle converts a zero-based cycle to the numbering used in vic-ii.txt
func docCycle(localCycle uint16) uint16 {
	if localCycle == 0 {
		return PalCyclesPerLine
	}
	return localCycle
}

func (v *VicII) Clock() {
	localCycle := v.cycle % v.dimensions.CyclesPerLine
	if !v.clockPhase2 {
		// ******** CLOCK PHASE 1 ********
		v.phase1Access(localCycle)
		v.updateState(docCycle(localCycle))
		if v.cpuBus != nil {
			v.cpuBus.ClockPh1()
		}
	} else {
		// ******** CLOCK PHASE 2 ********
		if v.cycle == 0 {
			v.screen.Flip()
		}
		if v.cpuBus != nil {
			v.cpuBus.ClockPh2()
		}
		if sprite, pCycle := getSpriteForCycle(localCycle); sprite != 0xff {
			if pCycle {
				v.sAccess(sprite, 0)
			} else {
				v.sAccess(sprite, 2)
			}
		}
		v.renderCycle(localCycle)

		// Move to next cycle
		v.cycle++
		if v.cycle >= v.dimensions.Cycles {
			v.cycle = 0
		}
	}
	v.clockPhase2 = !v.clockPhase2
}

// phase1Access performs the memory accesses that never disturb the CPU
func (v *VicII) phase1Access(localCycle uint16) {
	v.gfxPipe = v.gfxFetched
	v.gfxFetched.data = 0
	if localCycle >= 16 && localCycle <= 55 {
		v.gAccess()
	} else if sprite, pCycle := getSpriteForCycle(localCycle); sprite != 0xff {
		if pCycle {
			v.pAccess(sprite)
		} else {
			v.sAccess(sprite, 1)
		}
	}
	v.lastBitmapMode = v.bitmapMode
}

func (v *VicII) updateState(cycle uint16) {
	v.updateRasterLine(cycle)
	v.updateVerticalBorder(cycle)
	v.updateSprites(cycle)
	v.updateGraphics(cycle)

	// Does anyone need the bus in phase 2?
	needBus := v.badLine && cycle >= 15-baLeadTime && cycle <= 54
	if mask := spriteBAMask[cycle]; mask != 0 && !needBus {
		for i := range v.sprites {
			if v.sprites[i].dma && mask&(1<<uint(i)) != 0 {
				needBus = true
				break
			}
		}
	}
	v.setBA(needBus)

	if v.badLine && cycle >= 15 && cycle <= 54 {
		v.cAccess()
	}
}

func (v *VicII) updateRasterLine(cycle uint16) {
	// vic-ii.txt: 3.6.3. RASTER changes in cycle 1, except on line 0 where it happens in cycle 2
	switch cycle {
	case 1:
		// DEN may have been set as late as in the last cycle of line $30
		v.checkBadLinesAllowed()
		if v.rasterLine == lastDMALine {
			v.badLinesAllowed = false
		}
		v.badLine = false
		if line := v.cycle / v.dimensions.CyclesPerLine; line > 0 {
			v.rasterLine = line
		}
	case 2:
		if v.cycle < v.dimensions.CyclesPerLine {
			v.rasterLine = 0
			v.badLinesAllowed = false
			v.vcBase = 0 // vic-ii.txt: 3.7.2.1
			v.vc = 0
		}
	}

	// The interrupt triggers when the comparison goes from false to true. That's normally at the
	// beginning of a line, but could also be caused by writing to the compare register.
	match := v.rasterLine == v.rasterLineTrigger
	if match && !v.rasterMatch {
		v.irqRaster = true
		v.updateIRQ()
	}
	v.rasterMatch = match
}

func (v *VicII) checkBadLinesAllowed() {
	if v.rasterLine == firstDMALine && v.enable {
		v.badLinesAllowed = true
	}
}

func (v *VicII) updateVerticalBorder(cycle uint16) {
	top := v.dimensions.ContentTop24Lines
	if v.line25 {
		top = v.dimensions.ContentTop25Lines
	}
	if v.rasterLine == top && v.enable {
		v.vBorderFF = false
		v.vBorderPending = false
	}
	v.checkBottomBorder()
	if cycle == 1 {
		v.vBorderFF = v.vBorderPending
	}
}

// checkBottomBorder detects the start of the lower border. It doesn't take effect until the
// next line starts or the left edge of the window is reached.
func (v *VicII) checkBottomBorder() {
	bottom := v.dimensions.ContentBottom24Lines
	if v.line25 {
		bottom = v.dimensions.ContentBottom25Lines
	}
	if v.rasterLine == bottom {
		v.vBorderPending = true
	}
}

// vic-ii.txt: 3.8.1
func (v *VicII) updateSprites(cycle uint16) {
	switch cycle {
	case 16:
		for i := range v.sprites {
			s := &v.sprites[i]
			if s.expandYFF {
				s.mcBase = s.mc
				if s.mcBase == 0x3f {
					s.dma = false
				}
			}
		}
	case 55, 56:
		for i := range v.sprites {
			s := &v.sprites[i]
			if s.enabled && s.y == uint8(v.rasterLine) && !s.dma {
				s.dma = true
				s.mcBase = 0
				s.expandYFF = true // Inverted below if the sprite is expanded
			}
			if cycle == 56 && s.dma && s.expandedY {
				s.expandYFF = !s.expandYFF
			}
		}
	case 58:
		for i := range v.sprites {
			s := &v.sprites[i]
			s.mc = s.mcBase
			if !s.dma {
				s.displayEnabled = false
			} else if s.enabled && s.y == uint8(v.rasterLine) {
				s.displayEnabled = true
			}
		}
	}
}

// vic-ii.txt: 3.5 and 3.7.2
func (v *VicII) updateGraphics(cycle uint16) {
	v.checkBadLinesAllowed()
	if v.badLinesAllowed {
		v.badLine = v.rasterLine&0x07 == v.scrollY
		if v.badLine {
			v.displayState = true
		}
	}
	switch cycle {
	case 14:
		v.vc = v.vcBase
		v.vmli = 0
		if v.badLine {
			v.rc = 0
		}
	case 58:
		if v.rc == 7 {
			v.vcBase = v.vc
			v.displayState = v.badLine
		}
		if v.displayState {
			v.rc = (v.rc + 1) & 0x07
		}
	}
}

// setBA controls the BA output, which is connected to RDY on the CPU
func (v *VicII) setBA(low bool) {
	if !low {
		v.baCountdown = baLeadTime
	} else if v.baLow && v.baCountdown > 0 {
		v.baCountdown--
	}
	if low == v.baLow {
		return
	}
	v.baLow = low
	if v.cpuBus == nil {
		return
	}
	if low {
		v.cpuBus.RDY.PullDown()
	} else {
		v.cpuBus.RDY.Release()
	}
}

// ownsPhase2 returns true if BA has been low long enough for the VIC to take over the bus
func (v *VicII) ownsPhase2() bool {
	return v.baCountdown == 0
}

// updateIRQ makes the IRQ output reflect the interrupt latch and enable registers
func (v *VicII) updateIRQ() {
	active := v.irqActive()
	if active == v.irqLow {
		return
	}
	v.irqLow = active
	if v.cpuBus == nil {
		return
	}
	if active {
		v.cpuBus.NotIRQ.PullDown()
	} else {
		v.cpuBus.NotIRQ.Release()
	}
}

func (v *VicII) irqActive() bool {
	return v.irqRaster && v.irqRasterEnabled ||
		v.irqSpriteBg && v.irqSpriteBgEnabled ||
		v.irqSpriteSprite && v.irqSpriteSpriteEnabled ||
		v.irqLp && v.irqLpEnabled
}

// readMem reads from the 16K bank currently visible to the VIC
func (v *VicII) readMem(addr uint16) uint8 {
	return v.bus.ReadByte(v.bank | addr)
}

func (v *VicII) cAccess() {
	if !v.ownsPhase2() {
		// The CPU still has the bus. See vic-ii.txt: 3.14.6
		col := uint8(0x0f)
		if v.CPUDataBus != nil {
			col = v.CPUDataBus()
		}
		v.cBuf[v.vmli] = uint16(col&0x0f)<<8 | 0xff
		return
	}
	ch := v.readMem(v.screenMemPtr | v.vc)
	col := v.colorRam.ReadByte(v.vc) & 0x0f
	v.cBuf[v.vmli] = uint16(col)<<8 | uint16(ch)
}

func (v *VicII) gAccess() {
	if !v.displayState {
		addr := uint16(0x3fff)
		if v.extendedClr {
			addr = 0x39ff
		}
		v.gfxFetched = graphicsData{data: v.readMem(addr)}
	} else {
		cData := v.cBuf[v.vmli]
		var addr uint16
		if v.bitmapMode || v.lastBitmapMode {
			addr = v.charSetPtr&0x2000 | v.vc<<3 | v.rc
			if v.extendedClr {
				addr &= 0x39ff
			}
		} else {
			ch := cData & 0xff
			if v.extendedClr {
				ch &= 0x3f
			}
			addr = v.charSetPtr + (ch<<3 | v.rc)
		}
		v.gfxFetched = graphicsData{data: v.readMem(addr), cData: cData}

		// Increment counters and make sure they stay within 6 and 10 bits boundary respectively
		v.vmli = (v.vmli + 1) & 0x003f
		v.vc = (v.vc + 1) & 0x03ff
	}
	if v.vBorderFF {
		v.gfxFetched.data = 0 // Only background is shown if the border was opened
	}
}

func (v *VicII) pAccess(spriteIndex uint16) {
	addr := v.screenMemPtr | 0x03f8 | spriteIndex
	v.sprites[spriteIndex].pointer = uint16(v.readMem(addr)) << 6
}

// sAccess reads one of the three bytes of sprite data. The first and the last one are read in phase 2.
func (v *VicII) sAccess(spriteIndex uint16, index uint) {
	s := &v.sprites[spriteIndex]
	data := uint8(0)
	if s.dma {
		data = 0xff
		if index == 1 || v.ownsPhase2() {
			data = v.readMem(s.pointer | uint16(s.mc))
		}
		s.mc = (s.mc + 1) & 0x3f
	}
	shift := 16 - 8*index
	s.data = s.data&^(0xff<<shift) | uint32(data)<<shift
}

// setExpandedY handles writes to $d017. The flip-flop is forced to one as long as the bit is zero.
func (v *VicII) setExpandedY(s *Sprite, expanded bool) {
	if s.expandedY && !expanded && !s.expandYFF {
		if docCycle(v.cycle%v.dimensions.CyclesPerLine) == 15 {
			// MCBASE is being updated right now and ends up as a mix of the old and new value
			s.mc = 0x2a&(s.mcBase&s.mc) | 0x15&(s.mcBase|s.mc)
		}
		s.expandYFF = true
	}
	s.expandedY = expanded
}

// Returns the sprite for this cycle (or 0xff if no sprite) and 'true' if this is
// a p-access cycle.
func getSpriteForCycle(localCycle uint16) (uint16, bool) {
	if localCycle == 0 {
		return 2, false // Wrap around from cycle 63 on previous line
	}
	if localCycle <= 10 {
		return (localCycle-1)/2 + 3, localCycle&1 == 1
	}
	if localCycle >= 58 {
		return (localCycle - 58) / 2, localCycle&1 == 0
	}
	return 0xff, false
}
