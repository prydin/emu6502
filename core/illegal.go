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

// Undocumented 6510 instructions. They are side effects of how the instruction decoder is built
// and quite common in demos, partly because they are faster and partly because of their timing.
//
// The twelve JAM opcodes are intentionally left out. They lock up the real CPU.

// Constant in the unstable instructions ANE and LXA. Varies between chips and with temperature.
const unstableMagic = 0xee

func (c *CPU) initIllegal() {
	zp := []func(){c.fetchOperandLow}
	zpX := []func(){c.fetchOperandLow, c.addXToLowOperand}
	zpY := []func(){c.fetchOperandLow, c.addYToLowOperand}
	abs := []func(){c.fetchOperandLow, c.fetchOperandHigh}
	absX := []func(){c.fetchOperandLow, c.fetchOperandHighAndAddX, c.dummyRead}
	absY := []func(){c.fetchOperandLow, c.fetchOperandHighAndAddY, c.dummyRead}
	absXNoSkip := []func(){c.fetchOperandLow, c.fetchOperandHighAndAddXNoSkip, c.dummyRead}
	absYNoSkip := []func(){c.fetchOperandLow, c.fetchOperandHighAndAddYNoSkip, c.dummyRead}
	indX := []func(){c.fetchAddressLow, c.addXToAddress, c.fetchIndirectLow, c.fetchIndirectHigh}
	indY := []func(){c.fetchAddressLow, c.fetchIndirectLow, c.fetchIndirectHighAndAddY, c.dummyRead}
	indYNoSkip := []func(){c.fetchAddressLow, c.fetchIndirectLow, c.fetchIndirectHighAndAddYNoSkip, c.dummyRead}

	set := func(opcode uint8, mnemonic string, mode []func(), ops ...func()) {
		microcode := append(append([]func(){}, mode...), ops...)
		c.instructionSet[opcode] = MkInstr(mnemonic, microcode)
	}

	// Read-modify-write instructions combined with an accumulator operation. The opcodes are
	// laid out the same way for all of them.
	rmw := func(base uint8, name string, modify func(), combine func()) {
		store := func() {
			c.storeALU()
			combine()
		}
		set(base|0x03, name+"_INDX", indX, c.loadALU, modify, store)
		set(base|0x07, name+"_Z", zp, c.loadALU, modify, store)
		set(base|0x0f, name+"_A", abs, c.loadALU, modify, store)
		set(base|0x13, name+"_INDY", indYNoSkip, c.loadALU, modify, store)
		set(base|0x17, name+"_ZX", zpX, c.loadALU, modify, store)
		set(base|0x1b, name+"_AY", absYNoSkip, c.loadALU, modify, store)
		set(base|0x1f, name+"_AX", absXNoSkip, c.loadALU, modify, store)
	}
	rmw(0x00, "SLO", c.asl_alu, func() { c.a |= c.alu; c.updateNZ(c.a) })
	rmw(0x20, "RLA", c.rol_alu, func() { c.a &= c.alu; c.updateNZ(c.a) })
	rmw(0x40, "SRE", c.lsr_alu, func() { c.a ^= c.alu; c.updateNZ(c.a) })
	rmw(0x60, "RRA", c.ror_alu, func() { c.add(c.alu) })
	rmw(0xc0, "DCP", c.dec, func() { c.compareTwo(c.a, c.alu) })
	rmw(0xe0, "ISC", c.inc, func() { c.subtract(c.alu) })

	lax := c.withOperand(func(v uint8) {
		c.a, c.x = v, v
		c.updateNZ(v)
	})
	set(0xa3, "LAX_INDX", indX, lax)
	set(0xa7, "LAX_Z", zp, lax)
	set(0xaf, "LAX_A", abs, lax)
	set(0xb3, "LAX_INDY", indY, lax)
	set(0xb7, "LAX_ZY", zpY, lax)
	set(0xbf, "LAX_AY", absY, lax)

	sax := func() { c.writeByte(c.operand, c.a&c.x) }
	set(0x83, "SAX_INDX", indX, sax)
	set(0x87, "SAX_Z", zp, sax)
	set(0x8f, "SAX_A", abs, sax)
	set(0x97, "SAX_ZY", zpY, sax)

	// Immediate mode
	anc := c.withImmediate(func(v uint8) {
		c.a &= v
		c.updateNZ(c.a)
		c.updateFlag(FLAG_C, c.a&0x80 != 0)
	})
	set(0x0b, "ANC_I", nil, anc)
	set(0x2b, "ANC_I", nil, anc)
	set(0x4b, "ALR_I", nil, c.withImmediate(func(v uint8) {
		c.a &= v
		c.lsr(&c.a)
	}))
	set(0x6b, "ARR_I", nil, c.withImmediate(c.arr))
	set(0x8b, "ANE_I", nil, c.withImmediate(func(v uint8) {
		c.a = (c.a | unstableMagic) & c.x & v
		c.updateNZ(c.a)
	}))
	set(0xab, "LXA_I", nil, c.withImmediate(func(v uint8) {
		c.a = (c.a | unstableMagic) & v
		c.x = c.a
		c.updateNZ(c.a)
	}))
	set(0xcb, "SBX_I", nil, c.withImmediate(func(v uint8) {
		t := c.a & c.x
		c.compareTwo(t, v)
		c.x = t - v
	}))
	set(0xeb, "SBC_I", nil, c.sbc_i)

	set(0xbb, "LAS_AY", absY, c.withOperand(func(v uint8) {
		c.sp &= v
		c.a, c.x = c.sp, c.sp
		c.updateNZ(c.sp)
	}))

	// Stores where the value gets mixed up with the high byte of the address
	set(0x93, "SHA_INDY", indYNoSkip, func() { c.storeHigh(c.a & c.x) })
	set(0x9f, "SHA_AY", absYNoSkip, func() { c.storeHigh(c.a & c.x) })
	set(0x9c, "SHY_AX", absXNoSkip, func() { c.storeHigh(c.y) })
	set(0x9e, "SHX_AY", absYNoSkip, func() { c.storeHigh(c.x) })
	set(0x9b, "TAS_AY", absYNoSkip, func() {
		c.sp = c.a & c.x
		c.storeHigh(c.sp)
	})

	// NOPs with and without operands
	discard := c.withOperand(func(uint8) {})
	for _, op := range []uint8{0x1a, 0x3a, 0x5a, 0x7a, 0xda, 0xfa} {
		set(op, "NOP", nil, c.nop)
	}
	for _, op := range []uint8{0x80, 0x82, 0x89, 0xc2, 0xe2} {
		set(op, "NOP_I", nil, c.skipByte)
	}
	for _, op := range []uint8{0x04, 0x44, 0x64} {
		set(op, "NOP_Z", zp, discard)
	}
	for _, op := range []uint8{0x14, 0x34, 0x54, 0x74, 0xd4, 0xf4} {
		set(op, "NOP_ZX", zpX, discard)
	}
	set(0x0c, "NOP_A", abs, discard)
	for _, op := range []uint8{0x1c, 0x3c, 0x5c, 0x7c, 0xdc, 0xfc} {
		set(op, "NOP_AX", absX, discard)
	}
}

// withOperand creates a cycle that reads from the operand address and processes the result
func (c *CPU) withOperand(op func(v uint8)) func() {
	return func() {
		v := c.readByte(c.operand)
		if c.stunned {
			return
		}
		op(v)
	}
}

// withImmediate creates a cycle that reads an immediate operand and processes it
func (c *CPU) withImmediate(op func(v uint8)) func() {
	return func() {
		v := c.readByte(c.pc)
		if c.stunned {
			return
		}
		c.pc++
		op(v)
	}
}

// storeHigh stores v AND (high byte of base address + 1). If indexing crossed a page boundary,
// the stored value also ends up as the high byte of the address.
func (c *CPU) storeHigh(v uint8) {
	v &= c.baseHigh + 1
	if c.badAddress != c.operand {
		c.operand = uint16(v)<<8 | c.operand&0x00ff
	}
	c.writeByte(c.operand, v)
}

// arr is AND followed by ROR, but with flags coming from the adder
func (c *CPU) arr(v uint8) {
	t := c.a & v
	c.a = t>>1 | c.flags&FLAG_C<<7
	c.updateNZ(c.a)
	c.updateFlag(FLAG_V, (c.a^c.a<<1)&0x40 != 0)
	if c.flags&FLAG_D == 0 {
		c.updateFlag(FLAG_C, c.a&0x40 != 0)
		return
	}
	if t&0x0f+t&0x01 > 5 {
		c.a = c.a&0xf0 | (c.a+6)&0x0f
	}
	carry := uint16(t&0xf0)+uint16(t&0x10) > 0x50
	c.updateFlag(FLAG_C, carry)
	if carry {
		c.a += 0x60
	}
}
