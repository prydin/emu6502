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

package via

import (
	"testing"

	"github.com/prydin/emu6502/core"
	"github.com/stretchr/testify/require"
)

func newVIA() (*VIA, *core.TriState) {
	line := &core.TriState{}
	v := &VIA{}
	v.Init(line)
	return v, line
}

// cyclesUntil clocks the VIA until the interrupt line goes low and returns the number of cycles
func cyclesUntil(v *VIA, line *core.TriState, max int) int {
	for i := 1; i <= max; i++ {
		v.Clock()
		if !line.Get() {
			return i
		}
	}
	return -1
}

func TestTimer1OneShot(t *testing.T) {
	v, line := newVIA()
	v.WriteByte(IER, 0x80|IntT1)
	v.WriteByte(T1CL, 10)
	v.WriteByte(T1CH, 0)
	v.Clock() // The write cycle
	require.Equal(t, uint8(10), v.ReadByte(T1CL))
	require.Equal(t, 11, cyclesUntil(v, line, 100), "Interrupt N+1 cycles after the write cycle")
	require.Equal(t, uint8(0xff), v.ReadByte(T1CL), "Counter rolled over")
	require.True(t, line.Get(), "Reading T1CL clears the interrupt")
	require.Equal(t, -1, cyclesUntil(v, line, 70000), "One-shot only fires once")
}

func TestTimer1Continuous(t *testing.T) {
	v, line := newVIA()
	v.WriteByte(ACR, acrT1Continous)
	v.WriteByte(IER, 0x80|IntT1)
	v.WriteByte(T1CL, 100)
	v.WriteByte(T1CH, 0)
	v.Clock()
	require.Equal(t, 101, cyclesUntil(v, line, 1000))
	for i := 0; i < 3; i++ {
		v.WriteByte(IFR, IntT1)
		require.Equal(t, 102, cyclesUntil(v, line, 1000), "Period is N+2")
	}
}

func TestTimer2(t *testing.T) {
	v, line := newVIA()
	v.WriteByte(IER, 0x80|IntT2)
	v.WriteByte(T2CL, 0x34)
	v.WriteByte(T2CH, 0x01)
	v.Clock()
	require.Equal(t, 0x135, cyclesUntil(v, line, 1000))
	v.ReadByte(T2CL)
	require.Equal(t, -1, cyclesUntil(v, line, 70000), "Timer 2 is always one-shot")
}

func TestInterruptRegisters(t *testing.T) {
	v, line := newVIA()
	v.SetCA1(false)
	v.WriteByte(IFR, 0x7f)
	v.SetCA1(true) // Positive edge, but CA1 is set for negative edges
	require.Equal(t, uint8(0), v.ReadByte(IFR))
	v.SetCA1(false)
	require.Equal(t, uint8(IntCA1), v.ReadByte(IFR))
	require.True(t, line.Get(), "Not enabled")
	v.WriteByte(IER, 0x80|IntCA1|IntCB1)
	require.Equal(t, uint8(0x80|IntCA1|IntCB1), v.ReadByte(IER))
	require.False(t, line.Get())
	require.Equal(t, uint8(0x80|IntCA1), v.ReadByte(IFR))
	v.ReadByte(ORA)
	require.True(t, line.Get(), "Reading port A clears CA1")
	v.WriteByte(IER, IntCB1)
	require.Equal(t, uint8(0x80|IntCA1), v.ReadByte(IER))
}

func TestPortsAndLatching(t *testing.T) {
	v, _ := newVIA()
	var pins uint8
	v.PortB.OnOutput = func(p uint8) { pins = p }
	v.WriteByte(DDRB, 0x0f)
	v.WriteByte(ORB, 0x5a)
	require.Equal(t, uint8(0xfa), pins, "Inputs are high")
	v.PortB.SetInputs(0x30)
	require.Equal(t, uint8(0x3a), v.ReadByte(ORB))

	// Port A latches its input on the active edge of CA1
	v.WriteByte(ACR, acrLatchA)
	v.PortA.SetInputs(0x11)
	v.SetCA1(false)
	v.PortA.SetInputs(0x22)
	require.Equal(t, uint8(0x11), v.ReadByte(ORA))
	v.WriteByte(ACR, 0)
	require.Equal(t, uint8(0x22), v.ReadByte(ORA))
}

func TestCA2Modes(t *testing.T) {
	v, _ := newVIA()
	var levels []bool
	v.CA.OnOutput = func(high bool) { levels = append(levels, high) }
	v.WriteByte(PCR, modeLow<<1)
	v.WriteByte(PCR, modeHigh<<1)
	require.Equal(t, []bool{false, true}, levels)
	require.True(t, v.CA2())

	levels = nil
	v.WriteByte(PCR, modeHandshake<<1|0x01) // CA1 positive edge
	v.ReadByte(ORA)
	require.False(t, v.CA2(), "Handshake: low after reading port A")
	v.SetCA1(false)
	v.SetCA1(true)
	require.True(t, v.CA2(), "High again on the active edge of CA1")

	v.WriteByte(PCR, modePulse<<1)
	v.WriteByte(ORA, 0)
	require.False(t, v.CA2())
	v.Clock()
	require.True(t, v.CA2(), "Pulse lasts one cycle")

	// As an input, positive edge
	v.WriteByte(PCR, modeInputPositive<<1)
	v.SetCA2(false)
	require.Equal(t, uint8(0), v.ReadByte(IFR)&IntCA2)
	v.SetCA2(true)
	require.Equal(t, uint8(IntCA2), v.ReadByte(IFR)&IntCA2)
	v.ReadByte(ORA)
	require.Equal(t, uint8(0), v.ReadByte(IFR)&IntCA2, "Cleared by reading port A")
}
