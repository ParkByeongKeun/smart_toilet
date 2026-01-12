package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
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

// WeatherData 구조체 정의
type WeatherData struct {
	Time        string  `json:"time"`
	StationID   string  `json:"station_id"`
	WindDir     int     `json:"wind_direction"`
	WindSpeed   float64 `json:"wind_speed"`
	Temperature float64 `json:"temperature"`
	Humidity    float64 `json:"humidity"`
	Pressure    float64 `json:"pressure"`
	Rainfall    float64 `json:"rainfall"`
	PM10        float64 `json:"pm10"`        // PM10 (μg/m³)
	AirQuality  string  `json:"air_quality"` // 대기질 상태
}

// AirQualityData 대기질 데이터 구조체
type AirQualityData struct {
	PM10       float64 `json:"pm10"`
	AirQuality string  `json:"air_quality"`
}

// Config 설정 구조체
type Config struct {
	DeviceID       string `json:"device_id"`        // 예: "device_unknown"
	MQTTBroker     string `json:"mqtt_broker"`      // TLS 브로커 주소
	MQTTLocal      string `json:"mqtt_local"`       // 로컬 브로커 주소
	MQTTUsername   string `json:"mqtt_username"`    // MQTT 사용자명
	MQTTPassword   string `json:"mqtt_password"`    // MQTT 비밀번호
	SerialPort     string `json:"serial_port"`      // 시리얼 포트 경로
	SerialBaudRate int    `json:"serial_baud_rate"` // 시리얼 보드레이트
	// LED 전광판 프로토콜 버전 (1: 기존, 2: 신규 텍스트 명령형)
	SerialProtocolVersion int `json:"serial_protocol_version"`
}

var (
	latestSensor      SensorData
	latestWeather     WeatherData
	latestInstallAddr string
	lb_txt            string
	serialPort        serialLib.Port
	controlClient     mqttlib.Client
	lastPM10Status    string = "좋음" // PM10 이전 상태값 저장 (기본값: 좋음)
	appConfig         Config        // 전역 설정
	lastV2Text        string        // 프로토콜2에서 마지막으로 전송한 문구
	v2TModeSent       bool          // 프로토콜2 TMODE 전송 여부
	firstV2SendDone   bool          // 프로토콜2 최초 전송 여부

	displayMu sync.Mutex
	stopLoop  chan struct{}

	// LED 텍스트 파일 경로
	ledTextFilePath = "/home/toilet/works/smart_toilet/led_text.txt"
	// 설정 파일 경로
	configFilePath = "/home/toilet/works/smart_toilet/.config"
)

func loadConfig() Config {
	defaultConfig := Config{
		DeviceID:              "device_unknown",
		MQTTBroker:            "tls://ijoon.iptime.org:25812",
		MQTTLocal:             "tcp://localhost:1883",
		MQTTUsername:          "ijoon",
		MQTTPassword:          "vXH5iVMqTfXB",
		SerialPort:            "/dev/ttyUSB0",
		SerialBaudRate:        115200,
		SerialProtocolVersion: 1,
	}

	if _, err := os.Stat(configFilePath); os.IsNotExist(err) {
		log.Printf("설정 파일이 없습니다. 기본 설정을 사용합니다: %s", configFilePath)
		return defaultConfig
	}

	data, err := ioutil.ReadFile(configFilePath)
	if err != nil {
		log.Printf("설정 파일 읽기 실패: %v, 기본 설정 사용", err)
		return defaultConfig
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		log.Printf("설정 파일 파싱 실패: %v, 기본 설정 사용", err)
		return defaultConfig
	}

	// 필수 필드가 비어있으면 기본값 사용
	if config.DeviceID == "" {
		config.DeviceID = defaultConfig.DeviceID
	}
	if config.MQTTBroker == "" {
		config.MQTTBroker = defaultConfig.MQTTBroker
	}
	if config.MQTTLocal == "" {
		config.MQTTLocal = defaultConfig.MQTTLocal
	}
	if config.MQTTUsername == "" {
		config.MQTTUsername = defaultConfig.MQTTUsername
	}
	if config.MQTTPassword == "" {
		config.MQTTPassword = defaultConfig.MQTTPassword
	}
	if config.SerialPort == "" {
		config.SerialPort = defaultConfig.SerialPort
	}
	if config.SerialBaudRate == 0 {
		config.SerialBaudRate = defaultConfig.SerialBaudRate
	}
	if config.SerialProtocolVersion == 0 {
		config.SerialProtocolVersion = defaultConfig.SerialProtocolVersion
	}

	log.Printf("설정 파일 로드 완료: DeviceID=%s, LED 프로토콜=%d", config.DeviceID, config.SerialProtocolVersion)
	return config
}

// loadLEDTextFromFile 파일에서 LED 텍스트를 읽어옵니다
func loadLEDTextFromFile() string {
	if _, err := os.Stat(ledTextFilePath); os.IsNotExist(err) {
		log.Printf("LED 텍스트 파일이 없습니다. 기본 메시지를 사용합니다.")
		return "살기 좋은 유성구! 테스트 중입니다."
	}

	data, err := ioutil.ReadFile(ledTextFilePath)
	if err != nil {
		log.Printf("LED 텍스트 파일 읽기 실패: %v", err)
		return "살기 좋은 유성구! 테스트 중입니다."
	}

	text := strings.TrimSpace(string(data))
	if text == "" {
		log.Printf("LED 텍스트 파일이 비어있습니다. 기본 메시지를 사용합니다.")
		return "살기 좋은 유성구! 테스트 중입니다."
	}

	log.Printf("LED 텍스트 파일에서 읽어온 메시지: %s", text)
	return text
}

// saveLEDTextToFile LED 텍스트를 파일에 저장합니다
func saveLEDTextToFile(text string) {
	// 디렉토리가 없으면 생성
	dir := "/home/toilet/works/smart_toilet"
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			log.Printf("디렉토리 생성 실패: %v", err)
			return
		}
		log.Printf("디렉토리 생성됨: %s", dir)
	}

	err := ioutil.WriteFile(ledTextFilePath, []byte(text), 0644)
	if err != nil {
		log.Printf("LED 텍스트 파일 저장 실패: %v", err)
	} else {
		log.Printf("LED 텍스트 파일에 저장됨: %s", text)
	}
}

func formatDisplayText(status string, weather WeatherData) string {
	// 현재 시간 가져오기
	now := time.Now()

	var timeStr string
	hour := now.Hour()
	minute := now.Minute()

	if hour == 0 {
		timeStr = fmt.Sprintf("오전 12:%02d", minute)
	} else if hour < 12 {
		timeStr = fmt.Sprintf("오전 %02d:%02d", hour, minute)
	} else if hour == 12 {
		timeStr = fmt.Sprintf("오후 12:%02d", minute)
	} else {
		timeStr = fmt.Sprintf("오후 %02d:%02d", hour-12, minute)
	}

	return fmt.Sprintf(
		"%s %s 온도 %2.1f℃ 습도 %2.0f%% 미세먼지 %s",
		status, timeStr, weather.Temperature, weather.Humidity, weather.AirQuality)
}

func main() {
	var err error

	appConfig = loadConfig()

	serialPortChan := make(chan serialLib.Port, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	go func() {
		retryInterval := 5 * time.Second

		port, err := serial.InitSerial(appConfig.SerialPort, appConfig.SerialBaudRate)
		if err == nil && port != nil {
			log.Println("시리얼 포트 초기화 성공")
			select {
			case serialPortChan <- port:
			case <-ctx.Done():
				port.Close()
			}
			return
		}
		if err != nil {
			log.Printf("시리얼 포트 초기화 실패: %v, %v 후 재시도", err, retryInterval)
		}

		ticker := time.NewTicker(retryInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				log.Println("시리얼 포트 초기화 타임아웃 (30초), 시리얼 없이 계속 진행")
				serialPortChan <- nil
				return
			case <-ticker.C:
				port, err := serial.InitSerial(appConfig.SerialPort, appConfig.SerialBaudRate)
				if err == nil && port != nil {
					log.Println("시리얼 포트 초기화 성공")
					select {
					case serialPortChan <- port:
					case <-ctx.Done():
						port.Close()
					}
					return
				}
				if err != nil {
					log.Printf("시리얼 포트 초기화 실패: %v, %v 후 재시도", err, retryInterval)
				}
			}
		}
	}()

	var port serialLib.Port
	select {
	case port = <-serialPortChan:
		if port != nil {
			log.Println("시리얼 포트 연결됨")
			defer func() {
				if port != nil {
					port.Close()
				}
			}()
		} else {
			log.Println("시리얼 포트 초기화 실패, 시리얼 없이 계속 진행")
		}
	case <-ctx.Done():
		log.Println("시리얼 포트 초기화 타임아웃 (30초), 시리얼 없이 계속 진행")
		port = nil
	}

	serialPort = port
	lastV2Text = ""
	v2TModeSent = false
	firstV2SendDone = false

	if port == nil {
		go func() {
			retryInterval := 5 * time.Second
			for {
				port, err := serial.InitSerial(appConfig.SerialPort, appConfig.SerialBaudRate)
				if err == nil && port != nil {
					log.Println("시리얼 포트 나중에 연결됨")
					displayMu.Lock()
					serialPort = port
					lastV2Text = ""
					v2TModeSent = false
					firstV2SendDone = false
					if stopLoop != nil {
						stopLoop = make(chan struct{})
						go displayLoop(serialPort, &latestWeather)
					}
					displayMu.Unlock()
					return
				}
				time.Sleep(retryInterval)
			}
		}()
	}
	controlClientID := fmt.Sprintf("controlClient_%s", randomString(5))
	receiveClientID := fmt.Sprintf("receiveClient_%s", randomString(5))

	tlsconfig := utils.NewTLSConfig()

	messageChan := make(chan string, 10)
	sensorDataChan := make(chan SensorData, 1)

	// 초기 메시지 설정 (파일에서 읽어오기)
	lb_txt = loadLEDTextFromFile()

	// controlClient 재구독 함수 정의
	resubscribeControlClient := func(client mqttlib.Client) {
		log.Println("controlClient 재구독 시작...")
		
		// device_id/lb 구독
		topicLB := fmt.Sprintf("%s/lb", appConfig.DeviceID)
		if err := mqtt.Subscribe(client, topicLB, 0, func(c mqttlib.Client, msg mqttlib.Message) {
			log.Printf("%s MQTT 메시지 수신: %s", topicLB, string(msg.Payload()))
			var payload Payload
			if err := json.Unmarshal(msg.Payload(), &payload); err != nil {
				log.Printf("lb 메시지 파싱 실패: %v", err)
				return
			}
			// 논블로킹 전송 (버퍼가 가득 차면 로그만 남기고 스킵)
			select {
			case messageChan <- payload.Action:
			default:
				log.Printf("경고: messageChan 버퍼 가득참, 메시지 스킵: %s", payload.Action)
			}
		}); err != nil {
			log.Printf("%s 재구독 실패: %v", topicLB, err)
		} else {
			log.Printf("%s 재구독 성공", topicLB)
		}

		// device_id/control 구독
		topicControl := fmt.Sprintf("%s/control", appConfig.DeviceID)
		if err := mqtt.Subscribe(client, topicControl, 0, func(c mqttlib.Client, msg mqttlib.Message) {
			var cmd ControlCommand
			if err := json.Unmarshal(msg.Payload(), &cmd); err != nil {
				log.Printf("control 메시지 파싱 실패: %v", err)
				return
			}

			log.Printf("control 명령 수신: %s", cmd.Command)

			switch cmd.Command {
			case "motor_start":
				control_toilet.InitMotor()
				control_toilet.MoterForward()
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
		}); err != nil {
			log.Printf("%s 재구독 실패: %v", topicControl, err)
		} else {
			log.Printf("%s 재구독 성공", topicControl)
		}
	}

	// receiveClient 재구독 함수 정의
	resubscribeReceiveClient := func(client mqttlib.Client) {
		log.Println("receiveClient 재구독 시작...")
		
		// device_id/sensor 구독
		topicSensor := fmt.Sprintf("%s/sensor", appConfig.DeviceID)
		if err := mqtt.Subscribe(client, topicSensor, 0, func(c mqttlib.Client, msg mqttlib.Message) {
			var data SensorData
			if err := json.Unmarshal(msg.Payload(), &data); err != nil {
				log.Printf("센서 데이터 파싱 실패: %v", err)
				return
			}
			// 논블로킹 전송
			select {
			case sensorDataChan <- data:
			default:
				log.Printf("경고: sensorDataChan 버퍼 가득참, 데이터 스킵")
			}
		}); err != nil {
			log.Printf("%s 재구독 실패: %v", topicSensor, err)
		} else {
			log.Printf("%s 재구독 성공", topicSensor)
		}

		// device_id/install_addr 구독
		topicInstallAddr := fmt.Sprintf("%s/install_addr", appConfig.DeviceID)
		if err := mqtt.Subscribe(client, topicInstallAddr, 0, func(c mqttlib.Client, msg mqttlib.Message) {
			latestInstallAddr = string(msg.Payload())
			log.Printf("설치 위치 수신: %s", latestInstallAddr)
		}); err != nil {
			log.Printf("%s 재구독 실패: %v", topicInstallAddr, err)
		} else {
			log.Printf("%s 재구독 성공", topicInstallAddr)
		}
	}

	// controlClient 초기화 (재구독 함수 전달)
	controlClient, err = mqtt.InitMQTT(appConfig.MQTTBroker, controlClientID, appConfig.MQTTUsername, appConfig.MQTTPassword, tlsconfig, resubscribeControlClient)
	if err != nil {
		log.Printf("dev sev MQTT 초기화 실패: %v", err)
	} else {
		log.Println("controlClient 초기화 성공, 초기 구독 시작...")
		resubscribeControlClient(controlClient)
	}

	// receiveClient 초기화 (재구독 함수 전달)
	receiveClient, err := mqtt.InitMQTT(appConfig.MQTTLocal, receiveClientID, appConfig.MQTTUsername, appConfig.MQTTPassword, nil, resubscribeReceiveClient)
	if err != nil {
		log.Printf("local MQTT 초기화 실패: %v", err)
	} else {
		log.Println("receiveClient 초기화 성공, 초기 구독 시작...")
		resubscribeReceiveClient(receiveClient)
	}
	go updateWeatherData()
	// 텍스트 표시 고루틴 (시리얼 포트가 있을 때만 실행)
	stopLoop = make(chan struct{})
	if serialPort != nil {
		go displayLoop(serialPort, &latestWeather)
	} else {
		log.Println("시리얼 포트가 없어 displayLoop 시작하지 않음")
	}
	go control_toilet.MonitorLevelSensor()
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

			// 센서 데이터를 MQTT로 발송
			publishSensorData(controlClient, data)
		}
	}()

	// 3분마다 날씨 데이터 가져오기
	go func() {
		ticker := time.NewTicker(3 * time.Minute)
		defer ticker.Stop()

		go updateWeatherData()

		for {
			select {
			case <-ticker.C:
				go updateWeatherData()
			}
		}
	}()

	// 메시지 수신 → 바로 표시
	for incomingText := range messageChan {
		log.Printf("수신된 메시지: %s", incomingText)

		// LED 텍스트를 파일에 저장
		saveLEDTextToFile(incomingText)

		displayMu.Lock()
		lb_txt = incomingText
		if stopLoop != nil {
			close(stopLoop) // 이전 루프 중단
		}
		stopLoop = make(chan struct{}) // 새 채널
		if serialPort != nil {
			go displayLoop(serialPort, &latestWeather)
		}
		displayMu.Unlock()

		text := formatDisplayText(lb_txt, latestWeather)
		log.Printf("즉시 출력: %s", text)
		if serialPort != nil {
			sendTextToLED(serialPort, text)
		}
	}

}

func displayLoop(port serialLib.Port, weather *WeatherData) {
	// 시리얼 포트가 없으면 루프 종료
	if port == nil {
		log.Println("시리얼 포트가 없어 표시 루프 종료")
		return
	}

	for {
		select {
		case <-stopLoop:
			log.Println("표시 루프 중단됨")
			return
		default:
			text := formatDisplayText(lb_txt, *weather)
			sendTextToLED(port, text)

			wait := calculateDisplayDuration(lb_txt) // lb_txt 대신 text 사용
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
	// 시리얼 포트가 없으면 스킵
	if port == nil {
		return
	}

	// 신규 프로토콜(v2) 사용 시 텍스트 기반 명령으로 전송
	if appConfig.SerialProtocolVersion == 2 {
		// 동일 텍스트면 재전송 생략 (반복 표출 중)
		if text == lastV2Text {
			return
		}

		// 최초 1회 TMODE 진입
		if !v2TModeSent {
			if err := serial.SendData(port, serial.BuildProtocol2TMode()); err != nil {
				log.Printf("TMODE 전송 실패(v2): %v", err)
				return
			}
			time.Sleep(500 * time.Millisecond) // 문서 예제와 동일하게 충분히 대기
			v2TModeSent = true
		}

		// 기존 반복 종료 (최초 전송은 스킵)
		if firstV2SendDone {
			if err := serial.SendData(port, serial.BuildProtocol2Fine()); err != nil {
				log.Printf("FINE 전송 실패(v2): %v", err)
			}
			time.Sleep(200 * time.Millisecond)
		}

		opts := serial.Protocol2Options{
			PX:     0,
			PY:     0,
			Effect: 8,   // 좌로 흐르기 예시
			Color:  2,   // 기본 YELLOW
			Font:   2,   // 기본 폰트
			Speed:  5,   // 예제값
			Repeat: 255, // 무한 반복
		}

		packet := serial.BuildProtocol2Scenario(text, opts)
		if err := serial.SendData(port, packet); err != nil {
			log.Printf("데이터 전송 실패(v2): %v", err)
			return
		}

		lastV2Text = text
		firstV2SendDone = true
		return
	}
	data := fmt.Sprintf("IDX=01,SPD=4,DLY=3,YSZ=2,FIX=0,EFF=040004000400,TXT=$C01$F00$W01$A00%s", text)
	packet, err := serial.BuildPacket(data)
	if err != nil {
		log.Printf("패킷 생성 실패: %v", err)
		return
	}

	if err := serial.SendData(port, packet); err != nil {
		log.Printf("데이터 전송 실패: %v", err)
		return
	}

	// fmt.Print("전송된 패킷 HEX: ")
	// for _, b := range packet {
	// 	fmt.Printf("%02X ", b)
	// }
	// fmt.Println()
}

func calculateDisplayDuration(text string) time.Duration {
	total := 0 * time.Millisecond
	//22 second -> 오후 02:20 온도 1 습도 1 미세먼지 1 시간
	//파라미터 text -> 위 기본 데이터를 제외한 텍스트
	baseTime := 22 * time.Second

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

// updateWeatherData 날씨 데이터를 업데이트하는 함수
func updateWeatherData() {
	log.Println("날씨 데이터 업데이트 시작...")

	// 기상청 API URL (세종 지역: 133)
	// 기상청 API URL (세종 지역: 133)
	url := "https://apihub.kma.go.kr/api/typ01/url/kma_sfctm2.php?stn=239&help=1&authKey=n5Lnm28-TVuS55tvPj1bAw"

	// API 요청 보내기
	resp, err := http.Get(url)
	if err != nil {
		log.Printf("날씨 API 요청 실패: %v", err)
		return
	}
	defer resp.Body.Close()

	// 응답 본문 읽기
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		log.Printf("날씨 API 응답 읽기 실패: %v", err)
		return
	}

	// 고정폭 텍스트 파싱
	weatherDataList := parseWeatherData(string(body))

	// 대기질 데이터 가져오기
	airQualityData := getAirQualityData()

	if len(weatherDataList) > 0 {
		// 첫 번째 데이터 사용
		weather := weatherDataList[0]
		weather.PM10 = airQualityData.PM10
		weather.AirQuality = airQualityData.AirQuality

		displayMu.Lock()
		latestWeather = weather

		// 데이터가 변경되었으므로 displayLoop 재시작하여 새로운 텍스트 길이 반영
		// if stopLoop != nil {
		// 	close(stopLoop) // 이전 루프 중단
		// }
		// stopLoop = make(chan struct{}) // 새 채널
		// go displayLoop(serialPort, &latestWeather)

		displayMu.Unlock()

		// 날씨 데이터를 MQTT로 발송
		publishWeatherData(controlClient, weather)

		log.Printf("날씨 데이터 업데이트 완료: 온도 %.1f℃, 습도 %.1f%%, 미세먼지 %s (%.1f μg/m³)",
			weather.Temperature, weather.Humidity, weather.AirQuality, weather.PM10)
	} else {
		log.Println("날씨 데이터 파싱 실패")
	}
}

func parseWeatherData(rawData string) []WeatherData {
	var weatherDataList []WeatherData

	scanner := bufio.NewScanner(strings.NewReader(rawData))
	dataStarted := false

	for scanner.Scan() {
		line := scanner.Text()

		// 데이터 시작 확인
		if strings.Contains(line, "#START7777") {
			dataStarted = true
			continue
		}

		// 데이터 종료 확인
		if strings.Contains(line, "#7777END") {
			break
		}

		// 헤더나 주석 라인 건너뛰기
		if !dataStarted || strings.HasPrefix(line, "#") || len(strings.TrimSpace(line)) == 0 {
			continue
		}

		// 데이터 라인 파싱
		if len(line) >= 80 {
			weatherData := parseDataLine(line)
			if weatherData != nil {
				weatherDataList = append(weatherDataList, *weatherData)
			}
		}
	}

	return weatherDataList
}

func parseDataLine(line string) *WeatherData {
	if len(line) < 80 {
		return nil
	}

	// 간단한 파싱: 공백으로 구분된 값들을 배열로 분리
	fields := strings.Fields(line)

	// 최소 필드 수 확인
	if len(fields) < 15 {
		return nil
	}

	// 각 필드 파싱
	timeStr := fields[0]      // TM: 관측시각
	stationID := fields[1]    // STN: 지점번호
	windDirStr := fields[2]   // WD: 풍향
	windSpeedStr := fields[3] // WS: 풍속

	// 기압, 기온, 습도, 강수량은 더 뒤쪽에 위치
	pressureStr := fields[7]     // PA: 현지기압
	temperatureStr := fields[11] // TA: 기온
	humidityStr := fields[13]    // HM: 상대습도
	rainfallStr := fields[9]     // RN: 강수량

	// 값 변환
	windDir := parseFloat(windDirStr)
	windSpeed := parseFloat(windSpeedStr)
	pressure := parseFloat(pressureStr)
	temperature := parseFloat(temperatureStr)
	humidity := parseFloat(humidityStr)
	rainfall := parseFloat(rainfallStr)

	// 유효하지 않은 데이터 필터링 (-9.0은 결측값)
	if temperature == -9.0 || humidity == -9.0 || pressure == -9.0 {
		return nil
	}

	return &WeatherData{
		Time:        timeStr,
		StationID:   stationID,
		WindDir:     int(windDir),
		WindSpeed:   windSpeed,
		Temperature: temperature,
		Humidity:    humidity,
		Pressure:    pressure,
		Rainfall:    rainfall,
		PM10:        -1.0, // 기본값, 나중에 대기질 API에서 업데이트
		AirQuality:  "",   // 기본값, 나중에 대기질 API에서 업데이트
	}
}

// getAirQualityData 대기질 데이터 가져오기 (공공데이터포털 대기질 예보 API)
func getAirQualityData() AirQualityData {
	// 공공데이터포털 대기질 예보 API URL
	url := "http://apis.data.go.kr/B552584/ArpltnInforInqireSvc/getMinuDustFrcstDspth"

	// 파라미터 설정 (오늘 날짜 사용)
	today := time.Now().Format("2006-01-02")
	params := map[string]string{
		"serviceKey": "47b863da39e2989ce3c63b260cadf3b9ef29e65d4dbaec3b44fda268840d50f6",
		"returnType": "xml",
		"numOfRows":  "100",
		"pageNo":     "1",
		"searchDate": today,
		"InformCode": "PM10",
	}

	// URL에 파라미터 추가
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		log.Printf("대기질 API 요청 생성 실패: %v", err)
		return AirQualityData{
			PM10:       45.8,
			AirQuality: getAirQualityStatus(45.8),
		}
	}

	// 쿼리 파라미터 추가
	q := req.URL.Query()
	for key, value := range params {
		q.Add(key, value)
	}
	req.URL.RawQuery = q.Encode()

	// API 호출
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("대기질 API 호출 실패: %v", err)
		return AirQualityData{
			PM10:       45.8,
			AirQuality: getAirQualityStatus(45.8),
		}
	}
	defer resp.Body.Close()

	// 응답 본문 읽기
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		log.Printf("대기질 API 응답 읽기 실패: %v", err)
		return AirQualityData{
			PM10:       45.8,
			AirQuality: getAirQualityStatus(45.8),
		}
	}

	// log.Println("XML 응답:", string(body))

	// XML 파싱하여 PM10 상태값 추출
	pm10Status := parseXMLAirQualityData(string(body))
	pm10Value := getPM10ValueFromStatus(pm10Status)

	return AirQualityData{
		PM10:       pm10Value,
		AirQuality: pm10Status,
	}
}

// parseXMLAirQualityData XML 대기질 데이터 파싱 (공공데이터포털 API)
func parseXMLAirQualityData(xmlData string) string {
	// PM10 데이터만 찾기 (informCode가 PM10인 항목)
	// 멀티라인 매칭을 위해 (?s) 플래그 사용
	pm10Pattern := `(?s)<informCode>PM10</informCode>.*?<informGrade>([^<]+)</informGrade>`

	// 정규식으로 PM10 등급 추출
	re := regexp.MustCompile(pm10Pattern)
	matches := re.FindStringSubmatch(xmlData)

	if len(matches) > 1 {
		gradeString := strings.TrimSpace(matches[1])
		log.Printf("XML에서 추출한 PM10 등급 문자열: %s", gradeString)

		// 세종 지역의 등급 추출
		daejeonPattern := `세종\s*:\s*([^,]+)`
		daejeonRe := regexp.MustCompile(daejeonPattern)
		daejeonMatches := daejeonRe.FindStringSubmatch(gradeString)

		if len(daejeonMatches) > 1 {
			daejeonGrade := strings.TrimSpace(daejeonMatches[1])
			log.Printf("세종 지역 PM10 등급: %s", daejeonGrade)

			// 유효한 등급인지 확인하고 이전값 업데이트
			switch daejeonGrade {
			case "좋음", "보통", "나쁨", "매우나쁨":
				lastPM10Status = daejeonGrade
				return daejeonGrade
			default:
				log.Printf("알 수 없는 세종 등급: %s, 이전값 사용: %s", daejeonGrade, lastPM10Status)
				return lastPM10Status
			}
		} else {
			log.Printf("세종 지역 등급을 찾을 수 없음, 이전값 사용: %s", lastPM10Status)
			return lastPM10Status
		}
	}

	// XML에서 PM10 등급을 찾지 못한 경우 이전값 반환
	log.Printf("XML에서 PM10 등급을 찾을 수 없음, 이전값 사용: %s", lastPM10Status)
	return lastPM10Status
}

// getAirQualityStatus 대기질 상태 판정 (PM10 기준)
func getAirQualityStatus(pm10 float64) string {
	// PM10 기준 (μg/m³)
	if pm10 <= 30 {
		return "좋음"
	} else if pm10 <= 80 {
		return "보통"
	} else if pm10 <= 150 {
		return "나쁨"
	} else {
		return "매우나쁨"
	}
}

// getPM10ValueFromStatus 상태값을 숫자 값으로 변환
func getPM10ValueFromStatus(status string) float64 {
	switch status {
	case "좋음":
		return 25.0
	case "보통":
		return 55.0
	case "나쁨":
		return 100.0
	case "매우나쁨":
		return 200.0
	default:
		log.Printf("알 수 없는 PM10 상태값: %s, 기본값 사용", status)
		return 25.0 // 기본값을 "좋음"에 해당하는 25.0으로 설정
	}
}

func parseFloat(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "-9" || s == "-9.0" || s == "" {
		return -9.0 // 결측값
	}

	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return -9.0
	}
	return val
}

// publishSensorData 센서 데이터를 MQTT로 발송
func publishSensorData(client mqttlib.Client, data SensorData) {
	if client == nil || !client.IsConnected() {
		log.Println("MQTT 클라이언트가 연결되지 않음, 센서 데이터 발송 스킵")
		return
	}

	// 온도 발송 (retained message)
	topicTemp := fmt.Sprintf("%s/data/temp", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicTemp, 0, true, fmt.Sprintf("%.1f", data.Temperature)); err != nil {
		log.Printf("온도 데이터 발송 실패: %v", err)
	}

	// 습도 발송 (retained message)
	topicHumidity := fmt.Sprintf("%s/data/humidity", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicHumidity, 0, true, fmt.Sprintf("%.1f", data.Humidity)); err != nil {
		log.Printf("습도 데이터 발송 실패: %v", err)
	}

	// PM10 상태값 발송 (retained message)
	pm10Status := getAirQualityStatus(data.Pm10)
	topicPM10 := fmt.Sprintf("%s/data/pm10", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicPM10, 0, true, pm10Status); err != nil {
		log.Printf("PM10 데이터 발송 실패: %v", err)
	}

	log.Printf("센서 데이터 MQTT 발송 완료: 온도 %.1f℃, 습도 %.1f%%, PM10 %s",
		data.Temperature, data.Humidity, pm10Status)
}

// publishWeatherData 날씨 데이터를 MQTT로 발송
func publishWeatherData(client mqttlib.Client, weather WeatherData) {
	if client == nil || !client.IsConnected() {
		log.Println("MQTT 클라이언트가 연결되지 않음, 날씨 데이터 발송 스킵")
		return
	}

	// 온도 발송 (retained message)
	topicTemp := fmt.Sprintf("%s/data/temp", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicTemp, 0, true, fmt.Sprintf("%.1f", weather.Temperature)); err != nil {
		log.Printf("날씨 온도 데이터 발송 실패: %v", err)
	}

	// 습도 발송 (retained message)
	topicHumidity := fmt.Sprintf("%s/data/humidity", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicHumidity, 0, true, fmt.Sprintf("%.1f", weather.Humidity)); err != nil {
		log.Printf("날씨 습도 데이터 발송 실패: %v", err)
	}

	// PM10 상태값 발송 (retained message)
	topicPM10 := fmt.Sprintf("%s/data/pm10", appConfig.DeviceID)
	if err := mqtt.Publish(client, topicPM10, 0, true, weather.AirQuality); err != nil {
		log.Printf("날씨 PM10 데이터 발송 실패: %v", err)
	}

	log.Printf("날씨 데이터 MQTT 발송 완료: 온도 %.1f℃, 습도 %.1f%%, PM10 %s",
		weather.Temperature, weather.Humidity, weather.AirQuality)
}
