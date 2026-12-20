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

// The SID produces one sample per clock cycle, i.e. around a million per second. Just picking every
// 22nd sample would fold the overtones down into the audible range, so they have to be filtered out
// first. It's done in two steps to save time: Average groups of four samples and then run a windowed
// sinc filter for each output sample.
const (
	boxSize      = 4
	kernelTaps   = 96
	kernelPhases = 128 // Number of positions between two input samples the kernel is calculated for
	passband     = 17000.0
)

type resampler struct {
	sum   float64
	count int

	// Each sample is stored twice, so there's always a contiguous block with the latest ones
	history [2 * kernelTaps]float64
	next    int

	kernel      [kernelPhases + 1][kernelTaps]float64
	nominalStep float64 // Input samples per output sample
	step        float64
	position    float64 // Position of the next output sample relative to the latest input sample
}

func newResampler(clockFreq, sampleRate float64) *resampler {
	inputRate := clockFreq / boxSize
	r := &resampler{nominalStep: inputRate / sampleRate}
	r.step = r.nominalStep
	r.position = r.step

	cutoff := 2 * (passband + 3500) / inputRate // Middle of the slope
	for phase := range r.kernel {
		sum := 0.0
		for i := range r.kernel[phase] {
			// Distance from the center of the kernel
			x := float64(i) - float64(kernelTaps-1)/2 + float64(phase)/kernelPhases - 0.5
			w := x / (kernelTaps/2 + 0.5)
			window := 0.42 + 0.5*math.Cos(math.Pi*w) + 0.08*math.Cos(2*math.Pi*w) // Blackman
			v := window
			if x != 0 {
				v *= math.Sin(math.Pi*cutoff*x) / (math.Pi * cutoff * x)
			}
			r.kernel[phase][i] = v
			sum += v
		}
		for i := range r.kernel[phase] {
			r.kernel[phase][i] /= sum
		}
	}
	return r
}

func (r *resampler) adjust(factor float64) {
	r.step = r.nominalStep / factor
}

// push adds an input sample. Returns true along with a sample if it's time to output one.
func (r *resampler) push(v float64) (float64, bool) {
	r.sum += v
	r.count++
	if r.count < boxSize {
		return 0, false
	}
	v = r.sum / boxSize
	r.sum = 0
	r.count = 0

	r.history[r.next] = v
	r.history[r.next+kernelTaps] = v
	r.next = (r.next + 1) % kernelTaps
	r.position--
	if r.position > 0 {
		return 0, false
	}

	phase := -r.position * kernelPhases
	index := int(phase)
	fraction := phase - float64(index)
	a, b := &r.kernel[index], &r.kernel[index+1]
	out := 0.0
	for i, sample := range r.history[r.next : r.next+kernelTaps] {
		out += sample * (a[i] + fraction*(b[i]-a[i]))
	}
	r.position += r.step
	return out, true
}
