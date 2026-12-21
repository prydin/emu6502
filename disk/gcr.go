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

// GCR (group code recording) turns every four bits into five, so that there are never more than two
// zeros in a row on the disk. The drive needs those changes to stay in step with the data. Ten or
// more ones in a row can't occur in data, so they're used as sync marks before every block.

var gcrCodes = [16]uint8{
	0x0a, 0x0b, 0x12, 0x13, 0x0e, 0x0f, 0x16, 0x17,
	0x09, 0x19, 0x1a, 0x1b, 0x0d, 0x1d, 0x1e, 0x15,
}

// Error codes in a D64 image that change how a sector is written
const (
	errHeaderNotFound   = 20
	errNoSync           = 21
	errDataNotFound     = 22
	errDataChecksum     = 23
	errHeaderChecksum   = 27
	errIDMismatch       = 29
	headerBlockID       = 0x08
	dataBlockID         = 0x07
	syncLength          = 5 // Bytes of $FF
	headerGap           = 9 // Bytes of $55 between the header and the data block
	gap                 = 0x55
	encodedHeaderLength = 10
	encodedDataLength   = 325
	encodedSectorLength = syncLength + encodedHeaderLength + headerGap + syncLength + encodedDataLength
)

// SpeedZone returns the speed at which a track is written. The outer tracks are longer, so they're
// written faster to fit more data. 3 is the fastest.
func SpeedZone(track int) int {
	switch {
	case track <= 17:
		return 3
	case track <= 24:
		return 2
	case track <= 30:
		return 1
	default:
		return 0
	}
}

// TrackLength returns the number of bytes that fit on one revolution of a track at 300 rpm. A bit
// takes (16 - zone) / 4 microseconds.
func TrackLength(track int) int {
	return 200000 * 4 / (16 - SpeedZone(track)) / 8
}

// encodeGCR converts bytes to GCR. The length must be a multiple of four.
func encodeGCR(data []byte) []byte {
	out := make([]byte, 0, len(data)*5/4)
	for i := 0; i < len(data); i += 4 {
		var bits uint64
		for _, b := range data[i : i+4] {
			bits = bits<<10 | uint64(gcrCodes[b>>4])<<5 | uint64(gcrCodes[b&0x0f])
		}
		for shift := 32; shift >= 0; shift -= 8 {
			out = append(out, uint8(bits>>shift))
		}
	}
	return out
}

func repeat(b uint8, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

// EncodeTrack returns a track as it's written on the disk: every sector has a sync mark, a header
// block, a gap, another sync mark and the data block. Sectors with an error code in the image are
// damaged the way the code describes.
func (d *D64) EncodeTrack(track int) []byte {
	length := TrackLength(track)
	if track < 1 || track > d.tracks {
		return nil
	}
	sectors := SectorsPerTrack(track)
	sectorGap := (length - sectors*encodedSectorLength) / sectors
	id1, id2 := d.ID()
	out := make([]byte, 0, length)
	for sector := 0; sector < sectors; sector++ {
		code := d.ErrorCode(track, sector)
		sync := repeat(0xff, syncLength)
		if code == errNoSync {
			sync = repeat(gap, syncLength)
		}

		// Header
		header := []byte{headerBlockID, 0, uint8(sector), uint8(track), id2, id1, 0x0f, 0x0f}
		switch code {
		case errHeaderNotFound:
			header[0] = 0
		case errIDMismatch:
			header[4] ^= 0xff
		}
		header[1] = header[2] ^ header[3] ^ header[4] ^ header[5]
		if code == errHeaderChecksum {
			header[1] ^= 0xff
		}
		out = append(out, sync...)
		out = append(out, encodeGCR(header)...)
		out = append(out, repeat(gap, headerGap)...)

		// Data
		data := make([]byte, 0, 260)
		data = append(data, dataBlockID)
		data = append(data, d.Sector(track, sector)...)
		checksum := uint8(0)
		for _, b := range data[1:] {
			checksum ^= b
		}
		data = append(data, checksum, 0, 0)
		switch code {
		case errDataNotFound:
			data[0] = 0
		case errDataChecksum:
			data[257] ^= 0xff
		}
		out = append(out, sync...)
		out = append(out, encodeGCR(data)...)
		out = append(out, repeat(gap, sectorGap)...)
	}
	return append(out, repeat(gap, length-len(out))...)
}
