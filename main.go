package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"sync"
	"time"

	"smart_toilet/control_toilet"
	mqtt "smart_toilet/mqtt"
	serial "smart_toilet/serial" // 내부 시리얼 패키지
	utils "smart_toilet/utils"

	mqttlib "github.com/eclipse/paho.mqtt.golang"
	serialLib "go.bug.st/serial"
	// 외부 시리얼 라이브러리
)

type Payload struct {
	Action string `json:"action"`
}

type ControlCommand struct {
	Command string `json:"command"`
}

type SensorData struct {
	Temperature float64 `json:"temp"`
	Humidity    float64 `json:"rh"`
	Pm10        float64 `json:"pm10"`
	Pm2_5       float64 `json:"pm2.5"`
	VOC         float64 `json:"voc"`
	Motion      float64 `json:"motion"`
}

var (
	latestSensor      SensorData
	latestInstallAddr string
	lb_txt            string

	displayMu sync.Mutex
	stopLoop  chan struct{}
)

func formatDisplayText(status string, sensor SensorData) string {
	return fmt.Sprintf(
		"%s 온도 %2.0f℃ 습도 %2.0f%% 미세먼지 %2.0f 초미세먼지 %2.0f",
		status, sensor.Temperature, sensor.Humidity, sensor.Pm10, sensor.Pm2_5)
}

func main() {

	port, err := serial.InitSerialWithRetry("/dev/ttyUSB0", 115200, 5*time.Second)
	if err != nil {
		// 이 부분은 사실 InitSerialWithRetry에서 재시도 무한루프이므로 도달 안 함
		log.Printf("시리얼 포트 초기화 실패 (재시도): %v", err)
	}
	defer port.Close()

	controlClientID := fmt.Sprintf("controlClient_%s", randomString(5))
	receiveClientID := fmt.Sprintf("receiveClient_%s", randomString(5))

	tlsconfig := utils.NewTLSConfig()

	controlClient, err := mqtt.InitMQTT("tls://ijoon.iptime.org:25812", controlClientID, "ijoon", "vXH5iVMqTfXB", tlsconfig)

	if err != nil {
		log.Println("dev sev MQTT 초기화 실패: %v", err)
	}
	receiveClient, err := mqtt.InitMQTT("tcp://localhost:1883", receiveClientID, "ijoon", "vXH5iVMqTfXB", nil)
	if err != nil {
		log.Println("local MQTT 초기화 실패: %v", err)
	}

	messageChan := make(chan string)
	sensorDataChan := make(chan SensorData, 1)

	// 초기 메시지 설정
	lb_txt = "살기 좋은 유성구! 테스트 중입니다."
	// initialMsg := formatDisplayText(lb_txt, latestSensor)
	// sendTextToLED(port, initialMsg)
	// sendTextToLED(port, lb_txt)
	// 수동 제어 메시지
	_ = mqtt.Subscribe(controlClient, "device_1_ac/lb", 0, func(client mqttlib.Client, msg mqttlib.Message) {
		var payload Payload
		if err := json.Unmarshal(msg.Payload(), &payload); err != nil {
			log.Printf("lb 메시지 파싱 실패: %v", err)
			return
		}
		messageChan <- payload.Action
	})

	// 잘못된 sensor 구독 제거
	// 센서 데이터는 receiveClient에서만 받음

	// 센서 데이터
	_ = mqtt.Subscribe(receiveClient, "device_1_ac/sensor", 0, func(client mqttlib.Client, msg mqttlib.Message) {
		var data SensorData
		if err := json.Unmarshal(msg.Payload(), &data); err != nil {
			log.Printf("센서 데이터 파싱 실패: %v", err)
			return
		}
		sensorDataChan <- data
	})

	// 설치 위치 (male/female)
	_ = mqtt.Subscribe(receiveClient, "device_1_ac/install_addr", 0, func(client mqttlib.Client, msg mqttlib.Message) {
		latestInstallAddr = string(msg.Payload())
		log.Printf("설치 위치 수신: %s", latestInstallAddr)
	})

	_ = mqtt.Subscribe(controlClient, "device_1_ac/control", 0, func(client mqttlib.Client, msg mqttlib.Message) {
		var cmd ControlCommand
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil {
			log.Printf("control 메시지 파싱 실패: %v", err)
			return
		}

		log.Printf("control 명령 수신: %s", cmd.Command)

		switch cmd.Command {
		case "motor_start":
			control_toilet.InitMotor()
		case "motor_stop":
			control_toilet.MoterStop()
		case "motor_speed_up":
			control_toilet.MoterUp()
		case "motor_speed_down":
			control_toilet.MoterDown()
		case "spray_female", "spray_male", "fan_female", "fan_male", "fan_both", "spray_both", "stop_all":
			control_toilet.ControlI2C(cmd.Command)
		default:
			log.Printf("알 수 없는 명령: %s", cmd.Command)
		}
	})

	// // 텍스트 표시 고루틴
	// stopLoop = make(chan struct{})
	// go displayLoop(port, &latestSensor)
	// go control_toilet.MonitorLevelSensor()
	// 센서 데이터 최신값 저장
	go func() {
		for data := range sensorDataChan {
			latestSensor = data
			control_toilet.UpdateSensor(control_toilet.SensorData{
				Pm10:   data.Pm10,
				VOC:    data.VOC,
				Motion: fmt.Sprintf("%v", data.Motion), // motion이 float이면 string 변환 필요
			})
			control_toilet.ProcessSensor(control_toilet.GetLatestSensor())
		}
	}()

	// 메시지 수신 → 바로 표시
	for incomingText := range messageChan {
		log.Printf("수신된 메시지: %s", incomingText)

		// displayMu.Lock()
		lb_txt = incomingText
		// close(stopLoop)                // 이전 루프 중단
		// stopLoop = make(chan struct{}) // 새 채널
		// go displayLoop(port, &latestSensor)
		// displayMu.Unlock()

		// text := formatDisplayText(lb_txt, latestSensor)
		log.Printf("즉시 출력: %s", lb_txt)
		// sendTextToLED(port, lb_txt)
	}

}

func displayLoop(port serialLib.Port, sensor *SensorData) {
	for {
		select {
		case <-stopLoop:
			log.Println("표시 루프 중단됨")
			return
		default:
			text := formatDisplayText(lb_txt, *sensor)
			sendTextToLED(port, text)

			wait := calculateDisplayDuration(lb_txt)
			log.Printf("다음 표시까지 대기: %v", wait)
			timer := time.NewTimer(wait)
			select {
			case <-stopLoop:
				timer.Stop()
				log.Println("대기 중 루프 종료")
				return
			case <-timer.C:
			}
		}
	}
}

func sendTextToLED(port serialLib.Port, text string) {
	data := fmt.Sprintf("IDX=01,SPD=4,DLY=2,YSZ=2,FIX=0,EFF=040004000400,TXT=$C01$F00$W01$A00%s", text)
	packet, err := serial.BuildPacket(data)
	if err != nil {
		log.Printf("패킷 생성 실패: %v", err)
		return
	}

	if err := serial.SendData(port, packet); err != nil {
		log.Printf("데이터 전송 실패: %v", err)
		return
	}

	fmt.Print("전송된 패킷 HEX: ")
	for _, b := range packet {
		fmt.Printf("%02X ", b)
	}
	fmt.Println()
}

func calculateDisplayDuration(text string) time.Duration {
	total := 0 * time.Millisecond
	baseTime := 23 * time.Second

	for _, r := range text {
		switch {
		case isHangul(r):
			total += 800 * time.Millisecond
		case isUpper(r):
			total += 700 * time.Millisecond
		case isLower(r):
			total += 500 * time.Millisecond
		case isDigit(r):
			total += 400 * time.Millisecond
		case r == ' ':
			total += 400 * time.Millisecond
		default:
			total += 400 * time.Millisecond
		}
	}
	total += baseTime
	fmt.Printf("총 표시 시간: %v\n", total)
	return total
}

func isHangul(r rune) bool {
	return r >= 0xAC00 && r <= 0xD7A3
}
func isUpper(r rune) bool {
	return r >= 'A' && r <= 'Z'
}
func isLower(r rune) bool {
	return r >= 'a' && r <= 'z'
}
func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func randomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	rand.Seed(time.Now().UnixNano())
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	return string(b)
}
