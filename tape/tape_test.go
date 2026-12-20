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

package tape

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

func testData(n int) []byte {
	data := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(data)
	return data
}

func makeTAP(version uint8, data ...byte) []byte {
	header := make([]byte, tapHeaderSize)
	copy(header, tapSignature)
	header[12] = version
	binary.LittleEndian.PutUint32(header[16:], uint32(len(data)))
	return append(header, data...)
}

func TestEncodeDecode(t *testing.T) {
	data := testData(1000)
	tp := FromPrograms("test", Program{"HELLO", 0x0801, data}, Program{"CODE", 0xc000, data[:10]})
	require.Len(t, tp.Blocks, 5)
	for _, b := range tp.Blocks {
		require.True(t, b.Valid)
	}
	h := tp.Blocks[0].Data
	require.Equal(t, []byte{HeaderRelocatable, 0x01, 0x08, 0xe9, 0x0b}, h[:5])
	require.Equal(t, "HELLO           ", string(h[5:21]))
	require.Equal(t, data, tp.Blocks[1].Data)
	require.Equal(t, uint8(HeaderAbsolute), tp.Blocks[2].Data[0])
	require.Equal(t, data[:10], tp.Blocks[3].Data)
	require.Equal(t, uint8(HeaderEndOfTape), tp.Blocks[4].Data[0])
	require.False(t, tp.Blocks[4].IsHeader())
}

func TestDecode_SpeedAndJitter(t *testing.T) {
	data := testData(500)
	for _, speed := range []float64{0.85, 1, 1.15} {
		pulses := EncodeBlock(nil, data, dataLeader)
		r := rand.New(rand.NewSource(2))
		for i := range pulses {
			pulses[i] = int(float64(pulses[i])*speed) + r.Intn(41) - 20
		}
		blocks := decode(pulses)
		require.Len(t, blocks, 1)
		require.True(t, blocks[0].Valid)
		require.Equal(t, data, blocks[0].Data)
	}
}

func TestDecode_ErrorCorrection(t *testing.T) {
	data := testData(100)
	clean := EncodeBlock(nil, data, dataLeader)
	sync := decode(clean)[0].Sync
	position := func(n int) int { return sync + (countdownLength+n)*20 + 6 }
	second := (countdownLength+101)*20 + 2 + repeatLeader

	// Damage different bytes in each copy
	pulses := append([]int{}, clean...)
	pulses[position(10)] = longPulse
	pulses[position(50)+second] = longPulse
	blocks := decode(pulses)
	require.Len(t, blocks, 1)
	require.True(t, blocks[0].Valid)
	require.Equal(t, data, blocks[0].Data)

	// The same byte in both
	pulses[position(50)] = longPulse
	blocks = decode(pulses)
	require.Len(t, blocks, 1)
	require.False(t, blocks[0].Valid)

	// First copy cut short by a dropout
	pulses = append([]int{}, clean...)
	pulses[position(30)-6] = 5000
	blocks = decode(pulses)
	require.NotEmpty(t, blocks)
	last := blocks[len(blocks)-1]
	require.True(t, last.Valid)
	require.Equal(t, data, last.Data)
}

// Real tapes don't always look like the ones we make
func TestDecode_RealWorldVariations(t *testing.T) {
	header := makeHeader(HeaderAbsolute, "LOADER", 0x0302, 0x0304)
	header = append(header, 0x42) // One byte longer than usual
	var pulses []int
	for _, copy := range []uint8{firstCopy, 0} {
		pulses = appendShort(pulses, 2000)
		for i := uint8(countdownLength); i > 0; i-- {
			pulses = encodeByte(pulses, i|copy)
		}
		checksum := uint8(0)
		for _, b := range header {
			pulses = encodeByte(pulses, b)
			checksum ^= b
		}
		pulses = append(encodeByte(pulses, checksum), longPulse, shortPulse)
		pulses = append(pulses, 50000) // Long gap between the copies
	}
	pulses[2500] = longPulse // Damage the first copy
	blocks := decode(pulses)
	require.Len(t, blocks, 1)
	require.True(t, blocks[0].Valid)
	require.True(t, blocks[0].IsHeader())
	require.Equal(t, header, blocks[0].Data)
}

func TestDecode_Noise(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	pulses := make([]int, 200000)
	for i := range pulses {
		pulses[i] = []int{208, 384, 528, 688}[r.Intn(4)]
	}
	require.Empty(t, decode(pulses))
}

func TestParseTAP(t *testing.T) {
	tp, err := Parse("x.tap", makeTAP(1, 0x30, 0, 0x40, 0x42, 0x0f, 0x56))
	require.NoError(t, err)
	require.Equal(t, []int{0x180, 1000000, 0x2b0}, tp.Pulses)

	tp, err = Parse("x.tap", makeTAP(0, 0x30, 0, 0x56))
	require.NoError(t, err)
	require.Equal(t, []int{0x180, tapLongPause, 0x2b0}, tp.Pulses)

	// Truncated pause and wrong size
	content := makeTAP(1, 0x30, 0, 1)
	content[16] = 200
	tp, err = Parse("x.tap", content)
	require.NoError(t, err)
	require.Equal(t, []int{0x180}, tp.Pulses)

	for _, bad := range [][]byte{makeTAP(2, 1), makeTAP(1), []byte(tapSignature)} {
		_, err = Parse("x.tap", bad)
		require.Error(t, err)
	}
}

func makeT64(entries ...[]byte) []byte {
	content := make([]byte, t64HeaderSize)
	copy(content, "C64 tape image file")
	content[0x22] = uint8(len(entries))
	return append(content, bytes.Join(entries, nil)...)
}

func t64Entry(name string, start, end uint16, offset uint32) []byte {
	e := make([]byte, t64EntrySize)
	e[0], e[1] = 1, 0x82
	binary.LittleEndian.PutUint16(e[2:], start)
	binary.LittleEndian.PutUint16(e[4:], end)
	binary.LittleEndian.PutUint32(e[8:], offset)
	copy(e[16:], (name + "                ")[:16])
	return e
}

func TestParseT64(t *testing.T) {
	content := append(makeT64(
		t64Entry("ONE", 0x0801, 0x0804, 160),
		t64Entry("TWO", 0x1000, 0xc3c6, 163), // Bad end address
		make([]byte, t64EntrySize),
	), 1, 2, 3, 4, 5)
	programs, err := parseT64(content)
	require.NoError(t, err)
	require.Equal(t, []Program{{"ONE", 0x0801, []byte{1, 2, 3}}, {"TWO", 0x1000, []byte{4, 5}}}, programs)

	// Broken files must never crash
	for i := range content {
		_, _ = Parse("x.t64", content[:i])
	}
	content = makeT64(t64Entry("X", 1, 2, 0xffffffff))
	_, err = Parse("x.t64", content)
	require.Error(t, err)
}

func TestParsePRG(t *testing.T) {
	tp, err := Parse("My Game.PRG", []byte{0x01, 0x08, 1, 2, 3})
	require.NoError(t, err)
	require.Equal(t, "MY GAME", string(tp.Blocks[0].Data[5:12]))
	require.Equal(t, []byte{1, 2, 3}, tp.Blocks[1].Data)

	_, err = Parse("x.prg", []byte{0xff, 0xff, 1, 2})
	require.Error(t, err)
	_, err = Parse("x.txt", []byte("hello"))
	require.Error(t, err)
}

func TestDrive(t *testing.T) {
	var hits []int
	cycle := 0
	d := Drive{OnPulse: func() { hits = append(hits, cycle) }}
	run := func(n int) {
		for i := 0; i < n; i++ {
			cycle++
			d.Clock()
		}
	}
	d.Play()
	require.False(t, d.IsPlaying(), "There's no tape")
	d.Insert(New("", []int{10, 20, 30}))
	d.Play()
	run(100) // Motor is off
	require.Empty(t, hits)
	cycle = 0
	d.SetMotor(true)
	run(15)
	d.SetMotor(false) // Pauses in the middle of a pulse
	run(100)
	d.SetMotor(true)
	run(100)
	require.Equal(t, []int{10, 130, 160}, hits)
	require.Equal(t, 3, d.Position())
}
