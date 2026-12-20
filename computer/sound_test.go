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
	"math"
	"os"
	"testing"

	"github.com/beevik/go6502/asm"
	"github.com/prydin/emu6502/sid"
	"github.com/stretchr/testify/require"
)

type recorder struct {
	samples []float64
}

func (r *recorder) WriteSample(s int16) { r.samples = append(r.samples, float64(s)) }

// level returns the amplitude of a frequency
func level(samples []float64, freq float64) float64 {
	re, im := 0.0, 0.0
	for i, s := range samples {
		w := 1 - math.Cos(2*math.Pi*float64(i)/float64(len(samples)))
		a := 2 * math.Pi * freq * float64(i) / 44100
		re += w * s * math.Cos(a)
		im += w * s * math.Sin(a)
	}
	return 2 * math.Hypot(re, im) / float64(len(samples))
}

// Runs the sound demo from BASIC and checks that the right notes come out in the right order
func TestSoundDemo(t *testing.T) {
	c64, _ := bootC64(t)
	in, err := os.Open("../demos/sound.a65")
	require.NoError(t, err)
	defer in.Close()
	code, sourceMap, err := asm.Assemble(in, "sound.a65", os.Stderr, 0)
	require.NoError(t, err)
	c64.load(sourceMap.Origin, code.Code...)
	c64.load(0x0277, []uint8("SYS8192\r")...) // Keyboard buffer
	c64.load(0x00c6, 8)

	rec := &recorder{}
	c64.Sid.SetOutput(rec, sid.PalClock, 44100)
	for rec.samples == nil || c64.Bus.ReadByte(0x0315) == 0xea {
		c64.Clock()
	}
	rec.samples = nil
	runFrames(c64, 110)

	noteLength := 44100 * 7 * 16421 / sid.PalClock // The kernal sets the timer to 16421 cycles
	notes := []float64{220, 261.6, 329.6, 440, 329.6, 261.6, 220, 329.6, 174.6, 220, 261.6, 349.2}
	for i, want := range notes {
		// The start of the first note isn't known exactly, so look at the middle
		start := i*noteLength + noteLength/3
		samples := rec.samples[start : start+noteLength/2]
		best := 0.0
		for _, candidate := range []float64{174.6, 220, 261.6, 329.6, 349.2, 440} {
			// Other notes may be overtones of the bass, so include one of our own overtones
			if l := level(samples, candidate) * level(samples, candidate*2); l > best {
				best = l
				if candidate == want {
					best = math.Inf(1)
				}
			}
		}
		require.Truef(t, math.IsInf(best, 1), "Note %d", i)
	}
}
