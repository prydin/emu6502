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

type Voice struct {
	generator *Generator
	waveZero  soundSample // Bias introduced by D/A
	voiceDC   soundSample // Bias introduced by envelope generator
	envelope  *EnvelopeGenerator
}

func NewVoice(generator *Generator, envelopeGenerator *EnvelopeGenerator, chipType int) *Voice {
	v := Voice{
		generator: generator,
		envelope:  envelopeGenerator,
	}
	v.setChipType(chipType)
	v.reset()
	return &v
}

func (v *Voice) setChipType(chipType int) {
	// The DC biases are different across chip types.
	v.voiceDC = 0
	v.waveZero = 0x800
	if chipType == MOS6581 {
		v.waveZero = 0x380
		v.voiceDC = 0x800 * 0xff
	}
	v.generator.setChipType(chipType)
}

// writeRegister handles writes to the seven registers controlling the voice
func (v *Voice) writeRegister(reg uint16, data uint8) {
	g := v.generator
	switch reg {
	case REG_FREQ_LO:
		g.freq = g.freq&0xff00 | reg16(data)
	case REG_FREQ_HI:
		g.freq = g.freq&0x00ff | reg16(data)<<8
	case REG_PW_LO:
		g.pulseWidth = g.pulseWidth&0xf00 | reg12(data)
	case REG_PW_HI:
		g.pulseWidth = g.pulseWidth&0x0ff | reg12(data&0x0f)<<8
	case REG_CONTROL:
		g.setControl(data)
		v.envelope.setControl(reg8(data))
	case REG_ATTACK_DECAY:
		v.envelope.setAttackDecay(data)
	case REG_SUSTAIN_RELEASE:
		v.envelope.setSustainRelease(data)
	}
}

// normalized returns the output on a scale where the waveform has a peak-to-peak value of one at full volume
func (v *Voice) normalized() float64 {
	return float64(v.ReadOutput()) * (1.0 / (0xfff * 0xff))
}

func (v *Voice) ReadOutput() soundSample {
	return (soundSample(v.generator.ReadOutput())-v.waveZero)*soundSample(v.envelope.ReadOutput()) + v.voiceDC
}

func (v *Voice) reset() {
	v.generator.reset()
	v.envelope.reset()
}
