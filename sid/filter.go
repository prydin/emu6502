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

import "math"

// Bits in the mode/volume register
const (
	modeLowpass   = 0x10
	modeBandpass  = 0x20
	modeHighpass  = 0x40
	modeVoice3Off = 0x80
)

// Filter is the SID's state variable filter along with the mixer and the master volume. It's built
// from two integrators in a loop, which gives us low pass, band pass and high pass at the same time.
//
//	high = in - low - band/Q,  band = integral of high,  low = integral of band
//
// The integrators are stepped once per clock cycle. That's more than fast enough to keep the filter
// stable, since the cutoff frequency is never higher than about 2% of the clock frequency.
type Filter struct {
	fc      reg12 // Cutoff, 11 bits
	res     uint8 // Resonance, 4 bits
	routing uint8 // Bits 0-2: Send voice to the filter. Bit 3 is an external input that isn't connected
	mode    uint8 // Upper four bits of the register
	volume  float64

	chipType int
	step     float64 // Integrator gain per cycle. Depends on cutoff
	damping  float64 // 1/Q

	low, band float64
}

func (f *Filter) reset() {
	f.low = 0
	f.band = 0
	f.routing = 0
	f.setModeVolume(0)
	f.setCutoff(0)
	f.setResonance(0)
}

func (f *Filter) setChipType(chipType int) {
	f.chipType = chipType
	f.setCutoff(f.fc)
}

func (f *Filter) setCutoff(fc reg12) {
	f.fc = fc
	f.step = 2 * math.Pi * cutoffFrequency(f.chipType, fc) / PalClock
}

// setResonance sets Q, which goes from a flat response (0.7) to a moderate peak (1.7)
func (f *Filter) setResonance(res uint8) {
	f.res = res
	f.damping = 1 / (0.707 + float64(res)/15)
}

func (f *Filter) setModeVolume(data uint8) {
	f.mode = data & 0xf0
	f.volume = float64(data&0x0f) / 15
}

// cutoffFrequency translates a register value to Hz. The 8580 is close to linear. The 6581 is far from
// it and also varies a lot between individual chips. This S-shaped curve is an approximation of a
// typical one: Nearly nothing happens in the lower third, followed by a steep rise.
func cutoffFrequency(chipType int, fc reg12) float64 {
	x := float64(fc)
	if chipType == MOS8580 {
		return 30 + x/2047*(12500-30)
	}
	return 220 + 17780*(0.5+0.5*math.Tanh((x-1250)/400))
}

// mix routes the voices and returns the output of the chip
func (f *Filter) mix(v1, v2, v3 float64) float64 {
	var direct, in float64
	if f.routing&0x01 != 0 {
		in += v1
	} else {
		direct += v1
	}
	if f.routing&0x02 != 0 {
		in += v2
	} else {
		direct += v2
	}
	if f.routing&0x04 != 0 {
		in += v3
	} else if f.mode&modeVoice3Off == 0 { // Only disconnects the direct path
		direct += v3
	}

	high := in - f.low - f.band*f.damping
	f.band += f.step * high
	f.low += f.step * f.band

	// The real integrators and the summing stage are inverting, so high and low pass end up with
	// the opposite polarity of the voices that aren't filtered.
	out := direct
	if f.mode&modeLowpass != 0 {
		out -= f.low
	}
	if f.mode&modeBandpass != 0 {
		out += f.band
	}
	if f.mode&modeHighpass != 0 {
		out -= high
	}
	return out * f.volume
}

// outputStage is the simple circuit between the SID and the audio connector. It removes
// DC and the highest frequencies.
type outputStage struct {
	lowStep, highStep float64
	low, dc           float64
}

func newOutputStage(clockFreq float64) outputStage {
	return outputStage{
		lowStep:  2 * math.Pi * 16000 / clockFreq,
		highStep: 2 * math.Pi * 16 / clockFreq,
	}
}

func (o *outputStage) process(in float64) float64 {
	o.low += o.lowStep * (in - o.low)
	o.dc += o.highStep * (o.low - o.dc)
	return o.low - o.dc
}
