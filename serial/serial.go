package serial

import (
	"log"
	"time"

	"go.bug.st/serial"
)

func InitSerial(portName string, baudRate int) (serial.Port, error) {
	config := &serial.Mode{
		BaudRate: baudRate,
		Parity:   serial.NoParity,
		DataBits: 8,
		StopBits: serial.OneStopBit,
	}
	port, err := serial.Open(portName, config)
	if err != nil {
		return nil, err
	}
	return port, nil
}

func InitSerialWithRetry(portName string, baudRate int, retryInterval time.Duration) (serial.Port, error) {
	var port serial.Port
	var err error
	for {
		port, err = InitSerial(portName, baudRate)
		if err != nil {
			log.Printf("시리얼 포트 초기화 실패: %v, %v 후 재시도", err, retryInterval)
			time.Sleep(retryInterval)
			continue
		}
		log.Println("시리얼 포트 초기화 성공")
		return port, nil
	}
}

func SendData(port serial.Port, data []byte) error {
	_, err := port.Write(data)
	return err
}
