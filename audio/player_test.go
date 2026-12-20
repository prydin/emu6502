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

package audio

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuffering(t *testing.T) {
	p := newPlayer()
	out := make([]int16, 10)

	// Nothing is played until the buffer is half full
	for i := 1; i < bufferSize/2; i++ {
		p.WriteSample(int16(i))
	}
	p.read(out)
	require.Equal(t, make([]int16, 10), out)
	p.WriteSample(int16(bufferSize / 2))
	require.InDelta(t, 0.5, p.Fill(), 0.001)
	p.read(out)
	require.Equal(t, []int16{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, out)

	// Hold the last value when we run out
	rest := make([]int16, bufferSize)
	p.read(rest)
	require.Equal(t, int16(bufferSize/2), rest[bufferSize-1])
	require.True(t, p.filling)

	// Samples that don't fit are dropped
	for i := 0; i < bufferSize*2; i++ {
		p.WriteSample(int16(i))
	}
	require.Equal(t, 1.0, p.Fill())
	p.read(out)
	require.Equal(t, int16(0), out[0])
}

// Plays silence and checks that the device consumes samples at the right speed
func TestDevice(t *testing.T) {
	p, err := Open()
	if err != nil {
		t.Skip(err)
	}
	defer p.Close()
	start := time.Now()
	written := 0
	measure := func() (int, time.Duration) {
		p.mutex.Lock()
		defer p.mutex.Unlock()
		return written - p.count, time.Since(start)
	}
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
			for p.Fill() < 0.9 {
				p.WriteSample(0)
				written++
			}
		}
	}
	run(500 * time.Millisecond)
	played0, t0 := measure()
	run(3 * time.Second)
	played1, t1 := measure()
	rate := float64(played1-played0) / (t1 - t0).Seconds()
	t.Logf("%.0f samples per second", rate)
	require.InDelta(t, SampleRate, rate, SampleRate*0.02)
}
