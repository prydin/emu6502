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

package cia

import (
	"testing"

	"github.com/prydin/emu6502/core"
	"github.com/stretchr/testify/require"
)

// Runs for a number of cycles and returns the ones in which the line went low. Interrupts are
// acknowledged right away.
func interrupts(c *CIA, line *core.TriState, cycles int) (hits []int) {
	for i := 0; i < cycles; i++ {
		c.Clock()
		if !line.Get() {
			hits = append(hits, i)
			c.ReadByte(ICR)
		}
	}
	return
}

func startTimerA(c *CIA, latch uint16, control uint8) {
	c.WriteByte(TALO, uint8(latch))
	c.WriteByte(TAHI, uint8(latch>>8))
	c.WriteByte(CRA, control)
}

func TestTimerPeriod(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.Init(&bus)
	c.WriteByte(ICR, 0x81)
	startTimerA(&c, 62, 0x11)
	hits := interrupts(&c, &bus.NotIRQ, 1000)
	require.Len(t, hits, 15)
	for i := 1; i < len(hits); i++ {
		require.Equal(t, 63, hits[i]-hits[i-1], "Period should be latch + 1")
	}
}

func TestTimerOneShot(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.Init(&bus)
	c.WriteByte(ICR, 0x81)
	startTimerA(&c, 100, 0x19)
	require.Equal(t, uint8(0x09), c.ReadByte(CRA), "Force load is a strobe")
	require.Len(t, interrupts(&c, &bus.NotIRQ, 1000), 1)
	require.Equal(t, uint8(0x08), c.ReadByte(CRA), "Timer should have stopped")
	require.Equal(t, uint8(100), c.ReadByte(TALO), "Timer should have been reloaded")
}

func TestChainedTimers(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.Init(&bus)
	c.WriteByte(ICR, 0x82)
	c.WriteByte(TBLO, 4)
	c.WriteByte(TBHI, 0)
	c.WriteByte(CRB, 0x51)
	startTimerA(&c, 9, 0x11)
	hits := interrupts(&c, &bus.NotIRQ, 1000)
	require.Greater(t, len(hits), 10)
	for i := 1; i < len(hits); i++ {
		require.Equal(t, 50, hits[i]-hits[i-1])
	}
}

func TestInterruptControl(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.Init(&bus)

	// Not enabled: Flag is set, but no interrupt
	startTimerA(&c, 10, 0x19)
	for i := 0; i < 50; i++ {
		c.Clock()
	}
	require.True(t, bus.NotIRQ.Get())

	// Enabling it triggers the interrupt
	c.WriteByte(ICR, 0x81)
	c.Clock()
	require.False(t, bus.NotIRQ.Get())

	// Reading releases our own pull, but nobody else's
	bus.NotIRQ.PullDown()
	require.Equal(t, uint8(0x81), c.ReadByte(ICR))
	require.Equal(t, uint8(0x00), c.ReadByte(ICR))
	require.Equal(t, uint8(0x00), c.ReadByte(ICR))
	require.False(t, bus.NotIRQ.Get())
	bus.NotIRQ.Release()
	require.True(t, bus.NotIRQ.Get())
}

func TestFlagPin(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.Init(&bus)
	c.PulseFlag()
	c.Clock()
	require.True(t, bus.NotIRQ.Get())
	require.Equal(t, uint8(0x10), c.ReadByte(ICR))
	c.WriteByte(ICR, 0x90)
	c.PulseFlag()
	c.Clock()
	require.False(t, bus.NotIRQ.Get())
	require.Equal(t, uint8(0x90), c.ReadByte(ICR))
}

func TestNMIConnection(t *testing.T) {
	bus := core.Bus{}
	c := CIA{}
	c.InitNMI(&bus)
	c.WriteByte(ICR, 0x81)
	startTimerA(&c, 10, 0x11)
	require.NotEmpty(t, interrupts(&c, &bus.NotNMI, 50))
	require.True(t, bus.NotIRQ.Get())
}

func TestPortLatch(t *testing.T) {
	p := Port{PullUps: 0xff}
	var pins uint8
	p.OnOutput = func(v uint8) { pins = v }

	// Written while it's an input, which is how the kernal sets up the VIC bank
	p.internalWrite(0x07)
	require.Equal(t, uint8(0xff), pins)
	p.setDirection(0x3f)
	require.Equal(t, uint8(0xc7), pins)
	require.Equal(t, uint8(0x07), p.internalRead()&0x3f)
}
