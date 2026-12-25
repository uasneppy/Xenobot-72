package modules

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"regexp"
	"strconv"
)

// How long a clip and how many pages a PDF really has, read from the downloaded bytes. A provider bills by
// both, and the length Telegram gives is what the sender's client claimed, or nothing at all for an audio
// file sent as a document.

// chatMaxPDFPages is the longest PDF sent to a provider; a longer one is left out like any file it cannot read.
const chatMaxPDFPages = 30

// chatPDFInflateLimit bounds what the page count unpacks of one PDF's compressed object lists.
const chatPDFInflateLimit = 16 << 20

// chatAudioSeconds is the playing time of a clip chatSniffAudio named, and false when it cannot be told.
// Opus, MP3, AAC and WAV are measured by their content; the other containers by their own header.
func chatAudioSeconds(mimeType string, data []byte) (float64, bool) {
	switch mimeType {
	case "audio/ogg":
		return chatOggSeconds(data)
	case "audio/mp3":
		return chatFrameStreamSeconds(chatSkipID3(data), chatMP3Frame)
	case "audio/aac":
		return chatFrameStreamSeconds(data, chatADTSFrame)
	case "audio/wav":
		return chatWAVSeconds(data)
	case "audio/flac":
		// STREAMINFO is the first block: 20 bits of sample rate at byte 18, 36 bits of sample count from byte 21.
		if len(data) < 26 {
			return 0, false
		}
		rate := uint64(data[18])<<12 | uint64(data[19])<<4 | uint64(data[20])>>4
		samples := uint64(data[21]&0x0F)<<32 | uint64(binary.BigEndian.Uint32(data[22:]))
		return chatSamplesSeconds(samples, rate)
	case "audio/m4a":
		return chatMP4Seconds(data)
	}
	return 0, false
}

func chatSamplesSeconds(samples, rate uint64) (float64, bool) {
	if samples == 0 || rate == 0 {
		return 0, false
	}
	return float64(samples) / float64(rate), true
}

// chatOggSeconds adds up the packets of an Opus stream, which say their own length, or reads a Vorbis
// stream's last position.
func chatOggSeconds(data []byte) (float64, bool) {
	var (
		opus               float64
		vorbisRate, last   uint64
		packetStart, known = true, false
	)
	for {
		at := bytes.Index(data, []byte("OggS"))
		if at < 0 || len(data) < at+27 {
			break
		}
		page := data[at:]
		segments := int(page[26])
		if len(page) < 27+segments {
			break
		}
		if granule := binary.LittleEndian.Uint64(page[6:]); granule != ^uint64(0) {
			last = max(last, granule)
		}
		body := page[27+segments:]
		for _, lace := range page[27 : 27+segments] {
			segment := body[:min(int(lace), len(body))]
			body = body[len(segment):]
			if packetStart {
				switch {
				case bytes.HasPrefix(segment, []byte("OpusHead")):
					known = true
				case bytes.HasPrefix(segment, []byte("OpusTags")):
				case bytes.HasPrefix(segment, []byte("\x01vorbis")) && len(segment) >= 16:
					vorbisRate = uint64(binary.LittleEndian.Uint32(segment[12:]))
				default:
					opus += chatOpusPacketSeconds(segment)
				}
			}
			packetStart = lace < 255
		}
		data = body
	}
	if known {
		return opus, opus > 0
	}
	return chatSamplesSeconds(last, vorbisRate)
}

// chatOpusPacketSeconds reads a packet's first byte (RFC 6716, 3.1): the frame length and how many frames.
func chatOpusPacketSeconds(packet []byte) float64 {
	if len(packet) == 0 {
		return 0
	}
	config := packet[0] >> 3
	var ms float64
	switch {
	case config < 12:
		ms = []float64{10, 20, 40, 60}[config&3]
	case config < 16:
		ms = []float64{10, 20}[config&1]
	default:
		ms = []float64{2.5, 5, 10, 20}[config&3]
	}
	switch packet[0] & 3 {
	case 0:
		return ms / 1000
	case 3:
		if len(packet) < 2 {
			return 0
		}
		return ms * float64(packet[1]&63) / 1000
	}
	return 2 * ms / 1000
}

func chatSkipID3(data []byte) []byte {
	if len(data) < 10 || !bytes.HasPrefix(data, []byte("ID3")) {
		return data
	}
	size := 10 + int(data[6]&0x7F)<<21 | int(data[7]&0x7F)<<14 | int(data[8]&0x7F)<<7 | int(data[9]&0x7F)
	return data[min(size, len(data)):]
}

// chatFrameStreamSeconds walks a stream of frames that each say their size. It does not know the length of
// one that is mostly something else.
func chatFrameStreamSeconds(data []byte, frame func([]byte) (size int, seconds float64)) (float64, bool) {
	total, junk := 0.0, 0
	for at := 0; at < len(data); {
		size, seconds := frame(data[at:])
		if size <= 0 {
			at++
			junk++
			continue
		}
		at += size
		total += seconds
	}
	return total, total > 0 && junk <= len(data)/2
}

var (
	chatMP3Rates    = [3]int{44100, 48000, 32000}
	chatMP3Bitrates = map[string][15]int{
		"1-1": {0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		"1-2": {0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		"1-3": {0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
		"2-1": {0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		"2-2": {0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
	}
	chatADTSRates = [13]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}
)

// chatMP3Frame reads an MPEG audio frame header, and gives size 0 for anything else.
func chatMP3Frame(b []byte) (int, float64) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return 0, 0
	}
	version, layer := b[1]>>3&3, 4-int(b[1]>>1&3) // version 3 is MPEG 1, 2 is MPEG 2, 0 is MPEG 2.5
	rateIndex, bitIndex, padding := b[2]>>2&3, b[2]>>4, int(b[2]>>1&1)
	if version == 1 || layer == 4 || rateIndex == 3 || bitIndex == 0 || bitIndex == 15 {
		return 0, 0
	}
	rate, table, samples := chatMP3Rates[rateIndex], "1-", 1152
	if version != 3 {
		rate, table = rate/2, "2-"
		if version == 0 {
			rate /= 2
		}
	}
	switch {
	case layer == 1:
		samples = 384
	case layer == 3 && version != 3:
		samples = 576
	}
	tableLayer := layer
	if version != 3 && layer == 3 {
		tableLayer = 2 // MPEG 2 layers II and III share their bit rates
	}
	bitrate := chatMP3Bitrates[table+strconv.Itoa(tableLayer)][bitIndex] * 1000
	size := samples/8*bitrate/rate + padding
	if layer == 1 {
		size = (12*bitrate/rate + padding) * 4
	}
	return size, float64(samples) / float64(rate)
}

// chatADTSFrame reads an ADTS header, and gives size 0 for anything else.
func chatADTSFrame(b []byte) (int, float64) {
	if len(b) < 7 || b[0] != 0xFF || b[1]&0xF6 != 0xF0 || int(b[2]>>2&15) >= len(chatADTSRates) {
		return 0, 0
	}
	size := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5
	if size < 7 {
		return 0, 0
	}
	return size, 1024 * float64(b[6]&3+1) / float64(chatADTSRates[b[2]>>2&15])
}

func chatWAVSeconds(data []byte) (float64, bool) {
	perSecond := uint64(0)
	for at := 12; at+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[at+4:]))
		body := data[at+8:]
		switch string(data[at : at+4]) {
		case "fmt ":
			if len(body) < 16 {
				return 0, false
			}
			switch binary.LittleEndian.Uint16(body) {
			case 1, 3, 6, 7, 0xFFFE: // PCM, float, A-law, mu-law, extensible: a fixed number of bytes a second
			default:
				return 0, false
			}
			perSecond = uint64(binary.LittleEndian.Uint16(body[2:])) * uint64(binary.LittleEndian.Uint32(body[4:])) *
				uint64(binary.LittleEndian.Uint16(body[14:])) / 8
		case "data":
			// What is really there counts: a stream's header may give no size.
			return chatSamplesSeconds(uint64(len(body)), perSecond)
		}
		at += 8 + size + size&1
	}
	return 0, false
}

// chatMP4Seconds reads the movie header box.
func chatMP4Seconds(data []byte) (float64, bool) {
	at := bytes.Index(data, []byte("mvhd"))
	if at < 0 || len(data) < at+4+32 {
		return 0, false
	}
	box := data[at+4:]
	if box[0] == 1 {
		return chatSamplesSeconds(binary.BigEndian.Uint64(box[24:]), uint64(binary.BigEndian.Uint32(box[20:])))
	}
	return chatSamplesSeconds(uint64(binary.BigEndian.Uint32(box[16:])), uint64(binary.BigEndian.Uint32(box[12:])))
}

var (
	chatPDFPagePattern = regexp.MustCompile(`/Type\s*/Page(?:[^A-Za-z]|$)`)
	// chatPDFCountPattern is the page count of a node of the page tree; a bookmark list has a /Count too.
	chatPDFCountPattern = regexp.MustCompile(`/Type\s*/Pages\b[^>]*?/Count\s+(\d{1,9})|/Count\s+(\d{1,9})[^>]*?/Type\s*/Pages\b`)
)

// chatPDFPages counts a PDF's pages: its page objects, or the page tree's own count when that is larger. The
// compressed object lists of newer files are unpacked for it. 0 is a file whose pages cannot be told.
func chatPDFPages(data []byte) int {
	pages, count := chatPDFCountIn(data)
	left := int64(chatPDFInflateLimit)
	for rest := data; ; {
		at := bytes.Index(rest, []byte("/ObjStm"))
		if at < 0 {
			return max(pages, count)
		}
		rest = rest[at+len("/ObjStm"):]
		start := bytes.Index(rest[:min(len(rest), 512)], []byte("stream"))
		if start < 0 {
			continue
		}
		reader, err := zlib.NewReader(bytes.NewReader(bytes.TrimLeft(rest[start+len("stream"):], "\r\n")))
		if err != nil {
			continue
		}
		plain, _ := io.ReadAll(io.LimitReader(reader, left)) // what was unpacked before an error still counts
		if left -= int64(len(plain)); left <= 0 {
			return 0
		}
		more, tree := chatPDFCountIn(plain)
		pages, count = pages+more, max(count, tree)
	}
}

func chatPDFCountIn(data []byte) (pages, count int) {
	for _, m := range chatPDFCountPattern.FindAllSubmatch(data, -1) {
		n, _ := strconv.Atoi(string(m[1]) + string(m[2]))
		count = max(count, n)
	}
	return len(chatPDFPagePattern.FindAllIndex(data, -1)), count
}
