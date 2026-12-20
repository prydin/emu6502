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

package core

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Cycles per opcode without page crossings and with branches not taken. Zero means JAM.
var opcodeCycles = [256]int{
	7, 6, 0, 8, 3, 3, 5, 5, 3, 2, 2, 2, 4, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
	6, 6, 0, 8, 3, 3, 5, 5, 4, 2, 2, 2, 4, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
	6, 6, 0, 8, 3, 3, 5, 5, 3, 2, 2, 2, 3, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
	6, 6, 0, 8, 3, 3, 5, 5, 4, 2, 2, 2, 5, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
	2, 6, 2, 6, 3, 3, 3, 3, 2, 2, 2, 2, 4, 4, 4, 4,
	2, 6, 0, 6, 4, 4, 4, 4, 2, 5, 2, 5, 5, 5, 5, 5,
	2, 6, 2, 6, 3, 3, 3, 3, 2, 2, 2, 2, 4, 4, 4, 4,
	2, 5, 0, 5, 4, 4, 4, 4, 2, 4, 2, 4, 4, 4, 4, 4,
	2, 6, 2, 8, 3, 3, 5, 5, 2, 2, 2, 2, 4, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
	2, 6, 2, 8, 3, 3, 5, 5, 2, 2, 2, 2, 4, 4, 6, 6,
	2, 5, 0, 8, 4, 4, 6, 6, 2, 4, 2, 7, 4, 4, 7, 7,
}

func isBranch(op int) bool { return op&0x1f == 0x10 }

// Reads taking one more cycle when indexing crosses a page boundary
func hasPagePenalty(op int) bool {
	switch op & 0x1f {
	case 0x11:
		return op != 0x91
	case 0x13:
		return op == 0xb3
	case 0x19, 0x1d:
		return op&0xe0 != 0x80
	case 0x1b, 0x1f:
		return op == 0xbb || op == 0xbf
	case 0x1c:
		return op != 0x9c
	case 0x1e:
		return op == 0xbe
	}
	return false
}

func newTimingCPU(code ...uint8) (*CPU, *RAM, *Bus) {
	mem := &RAM{Bytes: make([]uint8, 0x10000)}
	bus := &Bus{}
	bus.Connect(mem, 0x0000, 0xffff)
	cpu := &CPU{}
	cpu.Init(bus)
	cpu.Reset()
	copy(mem.Bytes[0x1000:], code)
	cpu.instruction = nil
	cpu.SetPC(0x1000)
	return cpu, mem, bus
}

// Runs one instruction and returns the number of cycles it took
func stepInstruction(cpu *CPU) int {
	cpu.Clock()
	n := 1
	for cpu.microPc < len(cpu.instruction.Microcode) {
		cpu.Clock()
		n++
	}
	return n
}

func TestCycleCounts(t *testing.T) {
	for op := 0; op < 256; op++ {
		if opcodeCycles[op] == 0 {
			continue
		}
		run := func(index uint8, flags uint8) int {
			// Operand is $40f0 for absolute, $f0 for zero page. All pointers point to $40f0
			cpu, mem, _ := newTimingCPU(uint8(op), 0xf0, 0x40)
			for i := 0; i < 256; i += 2 {
				mem.Bytes[i], mem.Bytes[i+1] = 0xf0, 0x40
			}
			cpu.x, cpu.y, cpu.flags = index, index, flags
			return stepInstruction(cpu)
		}
		if isBranch(op) {
			// Offset is $f0 and goes to the previous page
			mask := []uint8{FLAG_N, FLAG_V, FLAG_C, FLAG_Z}[op>>6]
			taken, not := mask, uint8(0)
			if op&0x20 == 0 {
				taken, not = not, taken
			}
			require.Equalf(t, 2, run(0, not), "Opcode %02x not taken", op)
			require.Equalf(t, 4, run(0, taken), "Opcode %02x taken, other page", op)
			cpu, _, _ := newTimingCPU(uint8(op), 0x10)
			cpu.flags = taken
			require.Equalf(t, 3, stepInstruction(cpu), "Opcode %02x taken, same page", op)
			require.Equal(t, uint16(0x1012), cpu.pc)
			continue
		}
		require.Equalf(t, opcodeCycles[op], run(0x00, 0), "Opcode %02x", op)
		want := opcodeCycles[op]
		if hasPagePenalty(op) {
			want++
		}
		require.Equalf(t, want, run(0x10, 0), "Opcode %02x crossing page", op)
	}
}

const (
	opNOP = 0xea
	opINY = 0xc8
)

// cyclesToHandler pulls IRQ low so that it's visible from cycle n and returns the address pushed
// on the stack and the cycle at which the interrupt sequence had completed.
func cyclesToHandler(n int, code ...uint8) (uint16, int) {
	cpu, mem, bus := newTimingCPU(code...)
	mem.Bytes[0xfffe], mem.Bytes[0xffff] = 0x00, 0x20
	for cycle := 1; ; cycle++ {
		if cycle == n {
			bus.NotIRQ.PullDown()
		}
		cpu.Clock()
		if cpu.pc == 0x2000 {
			return uint16(mem.Bytes[0x01fd])<<8 | uint16(mem.Bytes[0x01fc]), cycle
		}
	}
}

func TestInterruptLatency(t *testing.T) {
	nops := []uint8{opNOP, opNOP, opNOP, opNOP, opNOP}
	// Seen in the first cycle of a NOP: serviced right after it
	ret, cycle := cyclesToHandler(1, nops...)
	require.Equal(t, uint16(0x1001), ret)
	require.Equal(t, 2+7, cycle)
	// Seen in the last cycle: too late, so another instruction is executed
	ret, cycle = cyclesToHandler(2, nops...)
	require.Equal(t, uint16(0x1002), ret)
	require.Equal(t, 4+7, cycle)
	// Taken branches within a page poll one cycle earlier
	ret, _ = cyclesToHandler(1, BCC_R, 0x00, opNOP, opNOP, opNOP)
	require.Equal(t, uint16(0x1002), ret)
	ret, _ = cyclesToHandler(2, BCC_R, 0x00, opNOP, opNOP, opNOP)
	require.Equal(t, uint16(0x1003), ret)
}

func TestInterruptFlagDelay(t *testing.T) {
	// CLI takes effect after the following instruction
	cpu, mem, bus := newTimingCPU(CLI, opNOP, opNOP)
	mem.Bytes[0xffff] = 0x20
	cpu.flags = FLAG_I
	bus.NotIRQ.PullDown()
	for cpu.pc != 0x2000 {
		cpu.Clock()
	}
	require.Equal(t, uint8(0x02), mem.Bytes[0x01fc])

	// SEI doesn't prevent an interrupt that is already there
	ret, _ := cyclesToHandler(1, SEI, opNOP, opNOP)
	require.Equal(t, uint16(0x1001), ret)
}

// The double IRQ raster stabilizer re-enables interrupts inside the handler and never returns
// from the first one.
func TestNestedIRQ(t *testing.T) {
	cpu, mem, bus := newTimingCPU(opNOP, opNOP, opNOP)
	mem.Bytes[0xffff] = 0x20
	copy(mem.Bytes[0x2000:], []uint8{CLI, opNOP, opNOP, opNOP})
	bus.NotIRQ.PullDown() // Never released
	entries := 0
	for i := 0; i < 100; i++ {
		cpu.Clock()
		if cpu.pc == 0x2000 {
			entries++
		}
	}
	require.Greater(t, entries, 2)
}

func TestNMIVectorAndEdge(t *testing.T) {
	cpu, mem, bus := newTimingCPU(opNOP, opNOP, opNOP)
	mem.Bytes[0xfffb] = 0x30
	mem.Bytes[0x3000] = JMP
	mem.Bytes[0x3002] = 0x30
	bus.NotNMI.PullDown()
	entries := 0
	for i := 0; i < 100; i++ {
		cpu.Clock()
		if cpu.instruction == &cpu.nmiPI && cpu.microPc == 0 {
			entries++
		}
	}
	require.Equal(t, 1, entries, "NMI is edge triggered")
}

func TestRDYStopsReadsOnly(t *testing.T) {
	// A one-byte instruction reads in its second cycle and must wait
	cpu, _, bus := newTimingCPU(opINY, opINY)
	cpu.Clock()
	bus.RDY.PullDown()
	for i := 0; i < 40; i++ {
		cpu.Clock()
	}
	require.Equal(t, uint8(0), cpu.y)
	bus.RDY.Release()
	cpu.Clock()
	require.Equal(t, uint8(1), cpu.y)

	// The three pushes of an interrupt sequence go through
	cpu, mem, bus := newTimingCPU(BRK)
	cpu.Clock()
	cpu.Clock()
	bus.RDY.PullDown()
	for i := 0; i < 40; i++ {
		cpu.Clock()
	}
	require.Equal(t, uint8(0xfa), cpu.sp)
	require.Equal(t, uint8(0x10), mem.Bytes[0x01fd])
	require.Equal(t, uint8(0x02), mem.Bytes[0x01fc])
}

func TestIllegalOpcodes(t *testing.T) {
	// LAX $10; DCP $11; SAX $12
	cpu, mem, _ := newTimingCPU(0xa7, 0x10, 0xc7, 0x11, 0x87, 0x12)
	mem.Bytes[0x10], mem.Bytes[0x11] = 0x5a, 0x5b
	stepInstruction(cpu)
	require.Equal(t, uint8(0x5a), cpu.a)
	require.Equal(t, uint8(0x5a), cpu.x)
	stepInstruction(cpu)
	require.Equal(t, uint8(0x5a), mem.Bytes[0x11])
	require.Equal(t, FLAG_Z|FLAG_C, cpu.flags&(FLAG_Z|FLAG_C))
	stepInstruction(cpu)
	require.Equal(t, uint8(0x5a), mem.Bytes[0x12])

	// SLO $10, ISC $11
	cpu, mem, _ = newTimingCPU(0x07, 0x10, 0xe7, 0x11)
	mem.Bytes[0x10], mem.Bytes[0x11] = 0x81, 0x01
	cpu.a = 0x10
	stepInstruction(cpu)
	require.Equal(t, uint8(0x02), mem.Bytes[0x10])
	require.Equal(t, uint8(0x12), cpu.a)
	require.Equal(t, FLAG_C, cpu.flags&FLAG_C)
	stepInstruction(cpu)
	require.Equal(t, uint8(0x02), mem.Bytes[0x11])
	require.Equal(t, uint8(0x10), cpu.a)
}
