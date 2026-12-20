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

// Package audio plays a stream of samples on the default sound device. It's currently only
// implemented for Windows.
package audio

import "sync"

// SampleRate is the number of samples played per second
const SampleRate = 44100

// Samples arrive in bursts, since the emulator runs an entire frame (about 900 samples) as fast as it
// can and then waits. The buffer has to be large enough to even that out.
const bufferSize = SampleRate / 10

// Player plays 16 bit mono samples. All functions may be called from any goroutine.
type Player struct {
	mutex   sync.Mutex
	samples [bufferSize]int16
	first   int
	count   int
	filling bool  // Waiting for the buffer to become half full before playing
	last    int16 // Last sample played

	stop chan struct{}
	done chan struct{}
}

// Open starts playing. Until there are samples to play, the output is silent.
func Open() (*Player, error) {
	p := newPlayer()
	if err := p.start(); err != nil {
		return nil, err
	}
	return p, nil
}

func newPlayer() *Player {
	return &Player{
		filling: true,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
}

// Close stops playing and releases the sound device. May only be called once.
func (p *Player) Close() {
	close(p.stop)
	<-p.done
}

// WriteSample adds a sample to the buffer. It never waits. If the buffer is full, the sample is dropped.
func (p *Player) WriteSample(sample int16) {
	p.mutex.Lock()
	if p.count < bufferSize {
		p.samples[(p.first+p.count)%bufferSize] = sample
		p.count++
	}
	p.mutex.Unlock()
}

// Fill returns how full the buffer is, from 0 to 1. The ideal is 0.5.
func (p *Player) Fill() float64 {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return float64(p.count) / bufferSize
}

// read gets the next samples to play. If we run out of samples, the last one is repeated, since
// jumping to zero would cause a click.
func (p *Player) read(out []int16) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if p.filling && p.count >= bufferSize/2 {
		p.filling = false
	}
	for i := range out {
		if p.count == 0 {
			p.filling = true
		}
		if !p.filling {
			p.last = p.samples[p.first]
			p.first = (p.first + 1) % bufferSize
			p.count--
		}
		out[i] = p.last
	}
}
