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

package sid

type Source interface {
	ReadOutput() soundSample
}

const (
	noiseSeed = 0x7ffff8

	// About 0.2 seconds. Varies a lot between chips and with temperature.
	floatingHoldCycles = 200000
)

type Generator struct {
	test     bool // Test mode (voice disabled, pulse output perpetual high)
	ringMod  bool // Ring modulator enabled
	sync     bool // Restart along with syncSource
	waveform reg8 // Waveform register

	syncTrigger bool // Triggers voice synch

	accumulator   reg24 // Counts up to 2^12 once every period
	shiftRegister reg24 // Shift register for

	freq       reg16 // Fout  = (Fn*Fclk/16777216)Hz
	pulseWidth reg12

	syncSource *Generator

	// Without a waveform, the output floats and keeps its last value for a while
	floating       reg12
	floatingCycles int

	// Wave combination tables
	wavePS  []reg12
	wavePT  []reg12
	waveST  []reg12
	wavePST []reg12
}

func NewGenerator() *Generator {
	g := &Generator{}
	g.setChipType(MOS8580)
	g.syncSource = g
	g.reset()
	return g
}

func (g *Generator) setChipType(chipType int) {
	if chipType == MOS6581 {
		g.wavePS, g.wavePT, g.waveST, g.wavePST = wave6581PS, wave6581PT, wave6581ST, wave6581PST
	} else {
		g.wavePS, g.wavePT, g.waveST, g.wavePST = wave8580PS, wave8580PT, wave8580ST, wave8580PST
	}
}

func (g *Generator) setControl(data uint8) {
	g.waveform = reg8(data >> 4)
	g.test = data&0x08 != 0
	g.ringMod = data&0x04 != 0
	g.sync = data&0x02 != 0
	if g.test {
		g.accumulator = 0
		g.shiftRegister = noiseSeed
		g.syncTrigger = false
	}
}

// shouldSync returns true if the source just started over and takes us with it. If the source was itself
// restarted in the same cycle, it never got that far.
func (g *Generator) shouldSync() bool {
	source := g.syncSource
	return g.sync && source.syncTrigger && !(source.sync && source.syncSource.syncTrigger)
}

func (g *Generator) Clock() {
	if g.floatingCycles > 0 {
		g.floatingCycles--
		if g.floatingCycles == 0 {
			g.floating = 0
		}
	}

	// No operation if test bit is set.
	if g.test {
		return
	}

	oldAcc := g.accumulator

	// Calculate new accumulator value
	g.accumulator += reg24(g.freq)
	g.accumulator &= 0xffffff

	// Did the most significant bit go high?
	g.syncTrigger = oldAcc&0x800000 == 0 && (g.accumulator&0x800000) != 0

	// Shift noise register once for each time accumulator bit 19 is set high.
	if oldAcc&0x080000 == 0 && g.accumulator&0x080000 != 0 {
		bit0 := ((g.shiftRegister >> 22) ^ (g.shiftRegister >> 17)) & 0x1
		g.shiftRegister <<= 1
		g.shiftRegister &= 0x7fffff
		g.shiftRegister |= bit0
	}
}

func (g *Generator) genSawtooth() reg12 {
	return reg12(g.accumulator >> 12)
}

func (g *Generator) genTriangle() reg12 {
	msb := g.accumulator
	if g.ringMod {
		msb ^= g.syncSource.accumulator
	}
	msb &= 0x800000
	if msb != 0 {
		return reg12(^g.accumulator>>11) & 0xfff
	} else {
		return reg12(g.accumulator>>11) & 0xfff
	}
}

func (g *Generator) genPulse() reg12 {
	// If test bit is set, we lock the output high. Otherwise, output high
	// if accumulator is greater than pulseWidth.
	if g.test || reg12(g.accumulator>>12) >= g.pulseWidth {
		return 0xfff
	} else {
		return 0x000
	}
}

// Generate noise using a simple LFSR. This is apparently how the real SID does it.
func (g *Generator) genNoise() reg12 {
	return reg12((g.shiftRegister&0x400000)>>11 |
		(g.shiftRegister&0x100000)>>10 |
		(g.shiftRegister&0x010000)>>7 |
		(g.shiftRegister&0x002000)>>5 |
		(g.shiftRegister&0x000800)>>4 |
		(g.shiftRegister&0x000080)>>1 |
		(g.shiftRegister&0x000010)<<1 |
		(g.shiftRegister&0x000004)<<2)
}

func (g *Generator) ReadOutput() reg12 {
	if g.waveform == 0 {
		return g.floating
	}
	g.floating = g.selectWaveform()
	g.floatingCycles = floatingHoldCycles
	return g.floating
}

func (g *Generator) selectWaveform() reg12 {
	switch g.waveform {
	default:
	case 0x0:
		return 0
	case 0x1:
		return g.genTriangle()
	case 0x2:
		return g.genSawtooth()
	case 0x3:
		return g.waveST[g.genSawtooth()] << 4
	case 0x4:
		return g.genPulse()
	case 0x5:
		return (g.wavePT[g.genTriangle()>>1] << 4) & g.genPulse()
	case 0x6:
		return (g.wavePS[g.genSawtooth()] << 4) & g.genPulse()
	case 0x7:
		return (g.wavePST[g.genSawtooth()] << 4) & g.genPulse()
	case 0x8:
		return g.genNoise()
	case 0x9:
		return 0
	case 0xa:
		return 0
	case 0xb:
		return 0
	case 0xc:
		return 0
	case 0xd:
		return 0
	case 0xe:
		return 0
	case 0xf:
		return 0
	}
	return 0 // Shouldn't happen
}

func (g *Generator) reset() {
	g.accumulator = 0
	g.shiftRegister = noiseSeed
	g.freq = 0
	g.pulseWidth = 0

	g.test = false
	g.ringMod = false
	g.sync = false
	g.waveform = 0
	g.floating = 0

	g.syncTrigger = false
}
