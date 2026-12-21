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

package disk

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFormat(t *testing.T) {
	d := Format("test disk", "ab")
	require.Equal(t, []byte("TEST DISK"), d.DiskName())
	id1, id2 := d.ID()
	require.Equal(t, []byte("AB"), []byte{id1, id2})
	require.Empty(t, d.Files())
	free := 0
	for track := 1; track <= Tracks; track++ {
		if track != DirTrack {
			free += int(d.Sector(DirTrack, 0)[4*track])
		}
	}
	require.Equal(t, 664, free, "A fresh disk has 664 blocks free")
	require.Equal(t, 174848, len(d.Bytes()))
}

func TestAddAndReadFiles(t *testing.T) {
	d := Format("files", "01")
	contents := map[string][]byte{}
	for i, size := range []int{0, 1, 253, 254, 255, 1000, 30000} {
		data := make([]byte, size)
		for j := range data {
			data[j] = uint8(i*7 + j)
		}
		name := string(rune('A'+i)) + "FILE"
		contents[name] = data
		require.NoError(t, d.AddFile(name, data))
	}
	// Enough files to need a second directory block
	for i := 0; i < 10; i++ {
		require.NoError(t, d.AddFile("EXTRA"+string(rune('0'+i)), []byte{1, 2, 3}))
	}
	files := d.Files()
	require.Len(t, files, 17)
	for _, f := range files {
		data, err := d.ReadFile(f)
		require.NoError(t, err)
		if want, ok := contents[string(f.Name)]; ok {
			require.Equal(t, want, data, string(f.Name))
			require.Equal(t, (len(want)+253)/254+map[bool]int{true: 1}[len(want) == 0], f.Blocks)
		}
		require.Equal(t, TypePRG, f.Type)
	}

	// Saving and loading again gives the same image
	again, err := Parse("copy", d.Bytes())
	require.NoError(t, err)
	require.Equal(t, d.Bytes(), again.Bytes())
}

func TestParse(t *testing.T) {
	for _, size := range []int{174848, 175531, 196608, 197376} {
		d, err := Parse("x", make([]byte, size))
		require.NoError(t, err, size)
		require.Equal(t, size, len(d.Bytes()))
	}
	_, err := Parse("x", make([]byte, 1000))
	require.Error(t, err)
}

var gcrDecode = func() map[uint8]uint8 {
	m := map[uint8]uint8{}
	for i, c := range gcrCodes {
		m[c] = uint8(i)
	}
	return m
}()

// Reads the bits of a track the way the drive does and returns the blocks found after each sync mark
func readBlocks(track []byte, maxBytes int) [][]byte {
	var blocks [][]byte
	bits := len(track) * 8
	ones := 0
	var current []byte
	var shift uint64
	count := 0
	// Go around twice, so that a block crossing the end of the track is complete
	for i := 0; i < 2*bits; i++ {
		bit := track[i%bits/8] >> (7 - i%8) & 1
		if bit == 1 {
			ones++
		} else {
			if ones >= 10 {
				if current != nil {
					blocks = append(blocks, current)
				}
				if i >= bits {
					return blocks // Back where we started
				}
				current, shift, count = []byte{}, 0, 0
			}
			ones = 0
		}
		if ones >= 10 || current == nil {
			continue
		}
		shift = shift<<1 | uint64(bit)
		count++
		if count == 40 && len(current) < maxBytes {
			for j := 3; j >= 0; j-- {
				hi := gcrDecode[uint8(shift>>(j*10+5)&0x1f)]
				lo := gcrDecode[uint8(shift>>(j*10)&0x1f)]
				current = append(current, hi<<4|lo)
			}
			count = 0
		}
	}
	return blocks
}

func TestEncodeTrack(t *testing.T) {
	d := Format("gcr", "xy")
	data := bytes.Repeat([]byte("0123456789"), 3000)
	require.NoError(t, d.AddFile("DATA", data))
	for _, track := range []int{1, 17, 18, 24, 25, 30, 31, 35} {
		gcr := d.EncodeTrack(track)
		require.Len(t, gcr, TrackLength(track))
		blocks := readBlocks(gcr, 260)
		sectors := SectorsPerTrack(track)
		require.Len(t, blocks, 2*sectors, "Track %d", track)
		for i := 0; i < sectors; i++ {
			header, block := blocks[2*i], blocks[2*i+1]
			require.Equal(t, []byte{headerBlockID, uint8(i) ^ uint8(track) ^ 'Y' ^ 'X', uint8(i), uint8(track), 'Y', 'X', 0x0f, 0x0f}, header[:8])
			require.Equal(t, uint8(dataBlockID), block[0])
			require.Equal(t, d.Sector(track, i), block[1:257])
			checksum := uint8(0)
			for _, b := range block[1:257] {
				checksum ^= b
			}
			require.Equal(t, checksum, block[257])
		}
	}
}

func TestEncodeTrackErrors(t *testing.T) {
	raw := Format("errors", "ab").Bytes()
	raw = append(raw, bytes.Repeat([]byte{1}, 683)...)
	raw[174848+2] = errDataChecksum // Track 1, sector 2
	raw[174848+3] = errHeaderNotFound
	raw[174848+4] = errNoSync
	d, err := Parse("errors", raw)
	require.NoError(t, err)
	blocks := readBlocks(d.EncodeTrack(1), 260)
	require.Len(t, blocks, 2*21-2, "Sector 4 has no sync marks, so it merges with sector 3")
	require.NotEqual(t, blocks[5][257], uint8(0), "Bad checksum on sector 2")
	require.Equal(t, uint8(0), blocks[6][0], "No header block ID on sector 3")
}
