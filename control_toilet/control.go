package control_toilet

import (
	"fmt"
	"log"
	"os/exec"
	"sync"
	"time"

	"github.com/stianeikeland/go-rpio/v4"
)

type SensorData struct {
	Pm10   float64
	VOC    float64
	Motion string
}

var (
	lastDisinfectTime time.Time
	disinfecting      bool
	mutex             sync.Mutex
)

var (
	pwma1   rpio.Pin
	pwma2   rpio.Pin
	pwmPin  rpio.Pin
	dutyMax = 1000.0
)

var (
	currentDuty     float64 = 20.0  // 초기 듀티값 20%
	dutyStep        float64 = 1.0   // 듀티 증가/감소 단위
	dutyMaxVal      float64 = 100.0 // 최대 듀티 100%
	dutyMinVal      float64 = 0.0   // 최소 듀티 0%
	gpioInitialized bool    = false // GPIO 초기화 상태
)

func ProcessSensor(data SensorData) {
	// PM10 조건
	if data.Pm10 >= 20 {
		go runScript("pm_warning.sh")
	}

	// VOC 조건
	if data.VOC >= 150 {
		go runScript("voc_warning.sh")
	}

	// 소독 조건 체크
	now := time.Now()
	if now.Hour() == 2 && now.Minute() < 2 && !disinfecting {
		go handleDisinfection(data)
	}
}

func handleDisinfection(initial SensorData) {
	mutex.Lock()
	if disinfecting {
		mutex.Unlock()
		return
	}
	disinfecting = true
	mutex.Unlock()

	log.Println("🧴 소독 시작")

	// 전체 소독 시간: 2분
	totalTime := 2 * time.Minute
	start := time.Now()
	elapsed := time.Duration(0)

	cmd := exec.Command("sh", "disinfect.sh")
	if err := cmd.Start(); err != nil {
		log.Printf("소독 스크립트 실행 실패: %v", err)
		return
	}

	// 상태 체크 루프
	for elapsed < totalTime {
		time.Sleep(2 * time.Second) // 주기적으로 체크

		// 센서 재확인 (예: 최신 값 받아오는 콜백 필요)
		latest := GetLatestSensor() // 추후 구현
		if latest.Motion != "none" {
			log.Println("🙅‍♂️ 사람이 감지되어 소독 일시 정지")
			_ = cmd.Process.Kill()
			for {
				time.Sleep(1 * time.Second)
				latest = GetLatestSensor()
				if latest.Motion == "none" {
					log.Println("✅ 사람이 사라져 소독 재개")
					break
				}
			}
			cmd = exec.Command("sh", "disinfect.sh")
			if err := cmd.Start(); err != nil {
				log.Printf("재시작 실패: %v", err)
				break
			}
		}

		elapsed = time.Since(start)
	}

	mutex.Lock()
	disinfecting = false
	mutex.Unlock()

	log.Println("🧴 소독 종료")
}

func runScript(scriptName string) {
	log.Printf("스크립트 실행: %s", scriptName)
	cmd := exec.Command("sh", scriptName)
	if err := cmd.Run(); err != nil {
		log.Printf("스크립트 실행 실패: %v", err)
	}
}

// 이건 main에서 최신 센서값을 동기화 해줘야 함
var latestSensor SensorData
var sensorMu sync.RWMutex

func UpdateSensor(data SensorData) {
	sensorMu.Lock()
	defer sensorMu.Unlock()
	latestSensor = data
}

func GetLatestSensor() SensorData {
	sensorMu.RLock()
	defer sensorMu.RUnlock()
	return latestSensor
}

func MonitorLevelSensor() {
	// GPIO가 이미 초기화되어 있는지 확인
	if !isGPIOInitialized() {
		if err := rpio.Open(); err != nil {
			log.Printf("GPIO 초기화 실패: %v", err)
			return
		}
		gpioInitialized = true
	}

	// BCM1 핀 (물리 28) - go-rpio 사용
	levelPin := rpio.Pin(1)
	levelPin.Input()
	levelPin.PullUp()

	fmt.Println("수위 감지 시작")

	for {
		if levelPin.Read() == rpio.Low {
			log.Println("수위 정상")
		} else {
			log.Println("수위 비정상: 보충해 주십시오: 소독액 분무를 중단합니다.")
		}
		time.Sleep(5 * time.Second)
	}
}

func InitMotor() {
	if err := rpio.Open(); err != nil {
		log.Fatalf("GPIO 초기화 실패: %v", err)
	}
	pwma1 = rpio.Pin(20)
	pwma2 = rpio.Pin(21)
	pwmPin = rpio.Pin(26)

	pwma1.Output()
	pwma2.Output()

	pwmPin.Pwm()
	pwmPin.Freq(10 * 1000) // 10kHz

	// 초기 듀티 설정
	MoterSetDuty(currentDuty)

	// GPIO 초기화 완료 표시
	gpioInitialized = true
}

// isGPIOInitialized GPIO 초기화 상태 확인
func isGPIOInitialized() bool {
	return gpioInitialized
}

func InitMotorWithDown() {
	InitMotor() // GPIO 및 PWM 초기화

	for i := 0; i < 5; i++ {
		MoterDown()
		time.Sleep(100 * time.Millisecond)
	}
}

func MoterForward() {
	pwma1.High()
	pwma2.Low()
	fmt.Println("forward")
}

func MoterStop() {
	// GPIO가 초기화되지 않은 경우 초기화
	if !isGPIOInitialized() {
		InitMotor()
	}

	pwma1.Low()
	pwma2.Low()
	fmt.Println("stop")
}

func MoterUp() {
	// GPIO가 초기화되지 않은 경우 초기화
	if !isGPIOInitialized() {
		InitMotor()
	}

	if currentDuty+dutyStep <= dutyMaxVal {
		currentDuty += dutyStep
		MoterSetDuty(currentDuty)
	} else {
		fmt.Println("PWM 듀티 최대값(100%)에 도달")
	}
}

func MoterDown() {
	// GPIO가 초기화되지 않은 경우 초기화
	if !isGPIOInitialized() {
		InitMotor()
	}

	if currentDuty-dutyStep >= dutyMinVal {
		currentDuty -= dutyStep
		MoterSetDuty(currentDuty)
	} else {
		fmt.Println("PWM 듀티 최소값(0%)에 도달")
	}
}

func MoterReverse() {
	pwma1.Low()
	pwma2.High()
	fmt.Println("reverse")
}

func MoterSetDuty(percent float64) {
	if !isGPIOInitialized() {
		InitMotor()
	}
	MoterForward()

	duty := uint32(percent * dutyMax / 100.0)
	pwmPin.DutyCycle(duty, uint32(dutyMax))
	fmt.Printf("PWM 듀티: %.1f%%\n", percent)
}

func runI2CCommand(cmdStr string) {
	log.Printf("I2C 커맨드 실행: %s", cmdStr)
	cmd := exec.Command("sh", "-c", cmdStr)
	if err := cmd.Run(); err != nil {
		log.Printf("I2C 커맨드 실행 실패: %v", err)
	}
}

func ControlI2C(command string) {
	switch command {
	case "spray_female":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x01")
	case "spray_male":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x02")
	case "fan_female":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x04")
	case "fan_male":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x08")
	case "fan_both":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x0C")
	case "spray_both":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x03")
	case "stop_all":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x00")
	default:
		log.Printf("알 수 없는 I2C 제어 명령: %s", command)
	}
}
