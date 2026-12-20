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

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

const testRate = 44100

type recorder struct {
	samples []float64
}

func (r *recorder) WriteSample(s int16) { r.samples = append(r.samples, float64(s)) }

// level returns the amplitude of one frequency in the recording
func (r *recorder) level(freq float64) float64 {
	re, im, sum := 0.0, 0.0, 0.0
	for i, s := range r.samples {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(len(r.samples)))
		a := 2 * math.Pi * freq * float64(i) / testRate
		re += w * s * math.Cos(a)
		im += w * s * math.Sin(a)
		sum += w
	}
	return 2 * math.Hypot(re, im) / sum
}

func (r *recorder) peakToPeak() float64 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range r.samples {
		lo = math.Min(lo, s)
		hi = math.Max(hi, s)
	}
	return hi - lo
}

func newTestSID(chip int) (*SID, *recorder) {
	s, r := New(chip), &recorder{}
	s.SetOutput(r, PalClock, testRate)
	s.WriteByte(REG_MODE_VOL, 0x0f)
	return s, r
}

func (s *SID) run(cycles int) {
	for i := 0; i < cycles; i++ {
		s.Clock()
	}
}

// play starts a note with full sustain
func (s *SID) play(voice int, hz float64, control uint8) {
	base := uint16(voice * regsPerVoice)
	f := uint16(hz*(1<<24)/PalClock + 0.5)
	s.WriteByte(base+REG_FREQ_LO, uint8(f))
	s.WriteByte(base+REG_FREQ_HI, uint8(f>>8))
	s.WriteByte(base+REG_PW_HI, 0x08)
	s.WriteByte(base+REG_SUSTAIN_RELEASE, 0xf0)
	s.WriteByte(base+REG_CONTROL, control)
}

// record lets everything settle and then records for a quarter of a second
func (s *SID) record(r *recorder) {
	s.run(PalClock / 10)
	r.samples = r.samples[:0]
	s.run(PalClock / 4)
}

func TestSID_Pitch(t *testing.T) {
	for voice := 0; voice < 3; voice++ {
		for _, control := range []uint8{0x11, 0x21, 0x41} {
			s, r := newTestSID(MOS8580)
			s.play(voice, 440, control)
			s.record(r)
			note := r.level(440)
			require.Greater(t, note, 2000.0)
			for _, other := range []float64{220, 415, 466, 660} {
				require.Less(t, r.level(other), note/100)
			}
		}
	}
}

func TestSID_SampleRate(t *testing.T) {
	s, r := newTestSID(MOS6581)
	s.run(PalClock)
	require.InDelta(t, testRate, len(r.samples), 1)
	r.samples = nil
	s.AdjustRate(1.01)
	s.run(PalClock)
	require.InDelta(t, testRate*1.01, len(r.samples), 1)
}

func TestSID_Volume(t *testing.T) {
	measure := func(sustain, volume uint8) float64 {
		s, r := newTestSID(MOS8580)
		s.play(0, 1000, 0x21)
		s.WriteByte(REG_SUSTAIN_RELEASE, sustain<<4)
		s.WriteByte(REG_MODE_VOL, volume)
		s.record(r)
		return r.level(1000)
	}
	full := measure(15, 15)
	require.InDelta(t, 5.0/15, measure(5, 15)/full, 0.01)
	require.InDelta(t, 5.0/15, measure(15, 5)/full, 0.01)
	require.Less(t, measure(0, 15), 1.0)
	require.Less(t, measure(15, 0), 1.0)
}

// All voices at full volume must fit in 16 bits
func TestSID_NoClipping(t *testing.T) {
	for _, chip := range []int{MOS6581, MOS8580} {
		s, r := newTestSID(chip)
		for i := 0; i < 3; i++ {
			s.play(i, 440, 0x41)
		}
		s.record(r)
		p := r.peakToPeak()
		require.Greater(t, p, 25000.0)
		require.Less(t, p, 60000.0)
	}
}

func TestSID_Filter(t *testing.T) {
	const low, high = 150.0, 3800.0
	measure := func(chip int, mode, routing uint8) (float64, float64) {
		s, r := newTestSID(chip)
		s.play(0, low, 0x11)
		s.play(1, high, 0x11)
		// Somewhere around 1 kHz
		cutoff := uint8(0x50)
		if chip == MOS8580 {
			cutoff = 0x14
		}
		s.WriteByte(REG_FC_HI, cutoff)
		s.WriteByte(REG_RES_FILT, routing)
		s.WriteByte(REG_MODE_VOL, mode|0x0f)
		s.record(r)
		return r.level(low), r.level(high)
	}
	for _, chip := range []int{MOS6581, MOS8580} {
		refLow, refHigh := measure(chip, 0, 0)

		l, h := measure(chip, modeLowpass, 3)
		require.InDelta(t, 1, l/refLow, 0.1)
		require.Less(t, h/refHigh, 0.1)

		l, h = measure(chip, modeHighpass, 3)
		require.Less(t, l/refLow, 0.05)
		require.InDelta(t, 1, h/refHigh, 0.1)

		l, h = measure(chip, modeBandpass, 3)
		require.Less(t, l/refLow, 0.4)
		require.Less(t, h/refHigh, 0.4)

		// Routed to the filter, but no output selected
		l, h = measure(chip, 0, 2)
		require.InDelta(t, 1, l/refLow, 0.1)
		require.Less(t, h/refHigh, 0.01)
	}
}

func TestSID_FilterStableAtExtremes(t *testing.T) {
	for _, chip := range []int{MOS6581, MOS8580} {
		s, r := newTestSID(chip)
		s.play(0, 3900, 0x41)
		s.WriteByte(REG_FC_LO, 0xff)
		s.WriteByte(REG_FC_HI, 0xff)
		s.WriteByte(REG_RES_FILT, 0xf1)
		s.WriteByte(REG_MODE_VOL, 0x7f)
		s.record(r)
		require.False(t, math.IsNaN(s.filter.low))
		require.Less(t, math.Abs(s.filter.low), 10.0)
	}
}

func TestSID_Voice3Off(t *testing.T) {
	s, r := newTestSID(MOS8580)
	s.play(2, 1000, 0x21)
	s.WriteByte(REG_MODE_VOL, 0x8f)
	s.record(r)
	require.Less(t, r.level(1000), 1.0)

	// Still audible through the filter
	s.WriteByte(REG_FC_HI, 0xff)
	s.WriteByte(REG_RES_FILT, 0x04)
	s.WriteByte(REG_MODE_VOL, 0x9f)
	s.record(r)
	require.Greater(t, r.level(1000), 2000.0)
}

func TestSID_ReadRegisters(t *testing.T) {
	s := New(MOS6581)
	s.WriteByte(0x12, 0x00)
	s.WriteByte(0x0f, 0x10) // Voice 3, frequency $1000
	s.WriteByte(0x14, 0xf0)
	s.WriteByte(0x12, 0x21) // Sawtooth
	seen := map[uint8]bool{}
	for i := 0; i < 4096; i++ {
		s.Clock()
		seen[s.ReadByte(REG_OSC3)] = true
	}
	require.Len(t, seen, 256, "Sawtooth should go through all values")
	require.Equal(t, uint8(0xff), s.ReadByte(REG_ENV3))
	require.Equal(t, uint8(0xff), s.ReadByte(REG_POTX))

	s.WriteByte(0x12, 0x20)
	s.run(100000)
	require.Equal(t, uint8(0), s.ReadByte(REG_ENV3))

	// Write-only registers return the last value written to any register, for a while
	s.WriteByte(REG_FC_HI, 0x55)
	require.Equal(t, uint8(0x55), s.ReadByte(REG_CONTROL))
	s.run(busHoldCycles)
	require.Equal(t, uint8(0), s.ReadByte(REG_CONTROL))
}

func TestSID_OSC3Noise(t *testing.T) {
	s := New(MOS6581)
	s.WriteByte(0x0f, 0xff)
	s.WriteByte(0x12, 0x80)
	seen := map[uint8]bool{}
	for i := 0; i < 20000; i++ {
		s.run(17)
		seen[s.ReadByte(REG_OSC3)] = true
	}
	require.Len(t, seen, 256, "Should be useful as a random number generator")
}

func TestSID_RegistersAreMirrored(t *testing.T) {
	s := New(MOS6581)
	s.WriteByte(0x20+REG_FREQ_HI, 0x12)
	s.WriteByte(0xe7, 0x34)
	require.Equal(t, reg16(0x1200), s.voices[0].generator.freq)
	require.Equal(t, reg16(0x0034), s.voices[1].generator.freq)
}

func TestGenerator_NoiseRate(t *testing.T) {
	g := NewGenerator()
	g.freq = 0x1000
	shifts := 0
	last := g.shiftRegister
	for i := 0; i < 4096; i++ { // One full turn of the accumulator
		g.Clock()
		if g.shiftRegister != last {
			shifts++
			last = g.shiftRegister
		}
	}
	require.Equal(t, 16, shifts)
}

func TestSID_HardSync(t *testing.T) {
	// Voice 1 restarts with voice 3, so its pitch is decided by voice 3 alone
	s, r := newTestSID(MOS8580)
	s.play(2, 300, 0x00)
	s.play(0, 430, 0x23)
	s.record(r)
	require.Greater(t, r.level(300), 1000.0)
	require.Less(t, r.level(430), 100.0)
}

func TestSID_RingModulation(t *testing.T) {
	// Produces the sum and difference of the frequencies, but not the frequencies themselves
	s, r := newTestSID(MOS8580)
	s.play(2, 300, 0x00)
	s.play(0, 1000, 0x15)
	s.record(r)
	require.Greater(t, r.level(700), 1000.0)
	require.Greater(t, r.level(1300), 1000.0)
	require.Less(t, r.level(1000), 100.0)
}

func TestSID_TestBit(t *testing.T) {
	s := New(MOS6581)
	s.play(2, 1000, 0x21)
	s.run(1234)
	s.WriteByte(0x12, 0x29)
	s.run(100)
	require.Equal(t, uint8(0), s.ReadByte(REG_OSC3))
	s.WriteByte(0x12, 0x49)
	require.Equal(t, uint8(0xff), s.ReadByte(REG_OSC3), "Pulse is high while test bit is set")
	s.WriteByte(0x12, 0x21)
	s.run(1)
	require.Equal(t, s.voices[2].generator.freq, reg16(s.voices[2].generator.accumulator), "Should start from zero")
}

// Samples can be played just by changing the volume, at least on the 6581
func TestSID_VolumeSamples(t *testing.T) {
	play := func(chip int) float64 {
		s, r := newTestSID(chip)
		for i := 0; i < 500; i++ {
			s.WriteByte(REG_MODE_VOL, uint8(i&1)*15)
			s.run(PalClock / 2000)
		}
		return r.level(1000)
	}
	require.Greater(t, play(MOS6581), 1000.0)
	require.Less(t, play(MOS8580), play(MOS6581)/10)
}

func TestResampler(t *testing.T) {
	gain := func(freq, measureAt float64) float64 {
		r := newResampler(PalClock, testRate)
		rec := recorder{}
		for i := 0; i < PalClock/5; i++ {
			if v, ok := r.push(math.Sin(2 * math.Pi * freq * float64(i) / PalClock)); ok {
				rec.samples = append(rec.samples, v)
			}
		}
		rec.samples = rec.samples[100:]
		return rec.level(measureAt)
	}
	for _, f := range []float64{50, 1000, 5000, 10000, 15000} {
		require.InDelta(t, 1, gain(f, f), 0.02, "%f", f)
	}
	// Frequencies we can't reproduce would otherwise show up at these frequencies
	require.Less(t, gain(30000, testRate-30000), 0.001)
	require.Less(t, gain(43100, 1000), 0.001)
	require.Less(t, gain(89200, 1000), 0.001)
	require.Less(t, gain(245312, 1000), 0.01)
}
