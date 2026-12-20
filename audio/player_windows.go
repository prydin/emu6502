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
	"fmt"
	"log"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// We talk directly to the waveOut functions in Windows

var (
	kernel32    = syscall.NewLazyDLL("kernel32.dll")
	createEvent = kernel32.NewProc("CreateEventW")

	winmm                  = syscall.NewLazyDLL("winmm.dll")
	waveOutOpen            = winmm.NewProc("waveOutOpen")
	waveOutPrepareHeader   = winmm.NewProc("waveOutPrepareHeader")
	waveOutUnprepareHeader = winmm.NewProc("waveOutUnprepareHeader")
	waveOutWrite           = winmm.NewProc("waveOutWrite")
	waveOutReset           = winmm.NewProc("waveOutReset")
	waveOutClose           = winmm.NewProc("waveOutClose")
)

const (
	waveMapper    = 0xffffffff // Default device
	waveFormatPCM = 1
	callbackEvent = 0x00050000
	headerDone    = 0x00000001

	deviceBuffers    = 4
	deviceBufferSize = SampleRate / 100
)

type waveFormat struct {
	formatTag      uint16
	channels       uint16
	samplesPerSec  uint32
	avgBytesPerSec uint32
	blockAlign     uint16
	bitsPerSample  uint16
	extraSize      uint16
}

type waveHeader struct {
	data          *int16
	bufferLength  uint32
	bytesRecorded uint32
	user          uintptr
	flags         uint32
	loops         uint32
	next          uintptr
	reserved      uintptr
}

type device struct {
	handle  uintptr
	event   syscall.Handle
	headers [deviceBuffers]waveHeader
	buffers [deviceBuffers][deviceBufferSize]int16
}

func (p *Player) start() error {
	if err := winmm.Load(); err != nil {
		return err
	}
	event, _, err := createEvent.Call(0, 0, 0, 0)
	if event == 0 {
		return err
	}
	d := &device{event: syscall.Handle(event)}
	format := waveFormat{
		formatTag:      waveFormatPCM,
		channels:       1,
		samplesPerSec:  SampleRate,
		avgBytesPerSec: SampleRate * 2,
		blockAlign:     2,
		bitsPerSample:  16,
	}
	if r, _, _ := waveOutOpen.Call(uintptr(unsafe.Pointer(&d.handle)), waveMapper,
		uintptr(unsafe.Pointer(&format)), event, 0, callbackEvent); r != 0 {
		syscall.CloseHandle(d.event)
		return fmt.Errorf("could not open sound device. Error code: %d", r)
	}
	for i := range d.headers {
		h := &d.headers[i]
		h.data = &d.buffers[i][0]
		h.bufferLength = deviceBufferSize * 2
		if r := d.call(waveOutPrepareHeader, h); r != 0 {
			d.close()
			return fmt.Errorf("could not prepare sound buffer. Error code: %d", r)
		}
		h.flags |= headerDone // Ready to be filled
	}
	go p.run(d)
	return nil
}

// call calls a function taking a buffer header as its parameter
func (d *device) call(proc *syscall.LazyProc, h *waveHeader) uintptr {
	r, _, _ := proc.Call(d.handle, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
	return r
}

func (d *device) close() {
	waveOutReset.Call(d.handle)
	for i := range d.headers {
		d.call(waveOutUnprepareHeader, &d.headers[i])
	}
	waveOutClose.Call(d.handle)
	syscall.CloseHandle(d.event)
}

// run keeps the device supplied with samples
func (p *Player) run(d *device) {
	defer close(p.done)
	defer d.close()
	next := 0
	for {
		// Buffers are always played in order
		for atomic.LoadUint32(&d.headers[next].flags)&headerDone != 0 {
			p.read(d.buffers[next][:])
			if r := d.call(waveOutWrite, &d.headers[next]); r != 0 {
				log.Printf("Sound stopped working. Error code: %d", r)
				return
			}
			next = (next + 1) % deviceBuffers
		}
		select {
		case <-p.stop:
			return
		default:
			syscall.WaitForSingleObject(d.event, 100)
		}
	}
}
