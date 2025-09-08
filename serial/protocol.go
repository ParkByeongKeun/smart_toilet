package serial

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"

	"go.bug.st/serial"
)

const (
	CMD_STX         = 0x02
	CMD_AD_ADD      = 0x84
	CMD_AD_DELETE   = 0x85
	CMD_ETX         = 0x03
	MAX_TEXT_LENGTH = 80
)

func BuildPacket(data string) ([]byte, error) {
	txtStart := strings.Index(data, "TXT=")
	if txtStart != -1 {
		text := data[txtStart+4:]
		if len([]rune(text)) > MAX_TEXT_LENGTH {
			text = string([]rune(text)[:MAX_TEXT_LENGTH])
		}
		data = data[:txtStart+4] + text
	}

	msgData := make([]byte, len(data)*2)
	for i, char := range []rune(data) {
		binary.LittleEndian.PutUint16(msgData[i*2:], uint16(char))
	}

	sendData := make([]byte, 1024)
	idx := 0
	crc := byte(CMD_STX + CMD_AD_ADD)

	sendData[idx] = CMD_STX
	idx++
	sendData[idx] = CMD_AD_ADD
	idx++
	len1 := byte(len(msgData) & 0x00FF)
	len2 := byte(len(msgData) >> 8)
	sendData[idx] = len1
	idx++
	sendData[idx] = len2
	idx++
	crc += len1 + len2

	for _, b := range msgData {
		sendData[idx] = b
		crc += b
		idx++
	}

	sendData[idx] = crc
	idx++
	sendData[idx] = CMD_ETX
	idx++

	return sendData[:idx], nil
}

func buildUTF16LEBytes(data string) []byte {
	encoded := utf16.Encode([]rune(data))
	buf := make([]byte, len(encoded)*2)
	for i, v := range encoded {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	return buf
}

func makePacket(cmdType byte, data string) []byte {
	dataBytes := buildUTF16LEBytes(data)

	packet := []byte{CMD_STX, cmdType}
	length := uint16(len(dataBytes))
	len1 := byte(length & 0x00FF)
	len2 := byte((length >> 8) & 0x00FF)
	packet = append(packet, len1, len2)
	packet = append(packet, dataBytes...)

	crc := byte(0)
	for _, b := range packet {
		crc += b
	}
	packet = append(packet, crc, CMD_ETX)
	return packet
}

// 광고 추가 (전광판에 텍스트 표시)
func AddAdvertisement(port serial.Port, text string, line, speed, delay int, effect string, rst int) error {
	if len([]rune(text)) > MAX_TEXT_LENGTH {
		text = string([]rune(text)[:MAX_TEXT_LENGTH])
	}

	var dataBuilder strings.Builder
	if rst != 0 {
		dataBuilder.WriteString(fmt.Sprintf("RST=%d,", rst))
	}
	dataBuilder.WriteString(fmt.Sprintf("LNE=%d,SPD=%d", line, speed))
	if effect != "" {
		dataBuilder.WriteString(fmt.Sprintf(",EFF=%s", effect))
	}
	dataBuilder.WriteString(fmt.Sprintf(",DLY=%d,TXT=%s", delay, text))

	packet := makePacket(CMD_AD_ADD, dataBuilder.String())
	_, err := port.Write(packet)
	return err
}

// 광고 삭제 (인덱스 번호 기준)
func DeleteAdvertisement(port serial.Port, index int) error {
	data := fmt.Sprintf("IDX=%d", index)
	packet := makePacket(CMD_AD_DELETE, data)
	_, err := port.Write(packet)
	return err
}
