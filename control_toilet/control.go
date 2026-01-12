package control_toilet

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/stianeikeland/go-rpio/v4"
)

var (
	pwma1   rpio.Pin
	pwma2   rpio.Pin
	pwmPin  rpio.Pin
	dutyMax = 100.0 // Python과 동일하게 0-100% 범위

	currentDuty     int           = 20    // 초기 듀티값 20% (Python과 동일한 int)
	dutyStep        int           = 1     // 듀티 증가/감소 단위
	dutyMaxVal      int           = 100   // 최대 듀티 100%
	dutyMinVal      int           = 0     // 최소 듀티 0%
	gpioInitialized bool          = false // GPIO 초기화 상태
	motorProcess    *exec.Cmd             // 모터 프로세스
	motorStdin      *bufio.Writer         // 모터 프로세스에 명령 전달
	motorMu         sync.Mutex            // 모터 프로세스 보호

	// 자동 프로세스 제어용
	autoSprayCancel  chan bool // 자동 프로세스 중단 신호
	autoSprayRunning bool      // 자동 프로세스 실행 상태
)

// InitMotor 모터 초기화 (Python과 동일한 방식)
func InitMotor() {
	motorMu.Lock()
	defer motorMu.Unlock()

	// 기존 프로세스가 죽어 있으면 상태를 초기화
	if motorProcess != nil && motorProcess.ProcessState != nil && motorProcess.ProcessState.Exited() {
		log.Printf("이전 모터 프로세스가 종료되어 상태를 리셋합니다.")
		resetMotorState()
	}

	if isGPIOInitialized() && motorStdin != nil {
		log.Printf("모터가 이미 초기화됨 - 초기화 건너뜀")
		return
	}

	log.Printf("모터 초기화 시작...")

	// Python 프로세스 시작 (키보드 입력 대신 stdin으로 명령 전달)
	cmd := exec.Command("sudo", "python3", "-c", `
import RPi.GPIO as GPIO
import sys
import time

PWMA1 = 20
PWMA2 = 21
D1 = 26
PWM_Hz = 10
PWM_Duty = 20

try:
    GPIO.setmode(GPIO.BCM)
    GPIO.setwarnings(False)
    GPIO.setup(PWMA1, GPIO.OUT)
    GPIO.setup(PWMA2, GPIO.OUT)
    GPIO.setup(D1, GPIO.OUT)

    print("PWM 초기화 시작...")
    p1 = GPIO.PWM(D1, PWM_Hz)
    p1.start(PWM_Duty)
    print("PWM 시작 완료")

    print("모터 방향 설정...")
    GPIO.output(PWMA1, 0)
    GPIO.output(PWMA2, 0)
    print("모터 정지 상태로 시작: 듀티 %d%%")

    while True:
        try:
            command = input().strip()
            if command == "f":
                GPIO.output(PWMA1, 1)
                GPIO.output(PWMA2, 0)
                print("forward")
            elif command == "s":
                GPIO.output(PWMA1, 0)
                GPIO.output(PWMA2, 0)
                print("stop")
            elif command == "u":
                PWM_Duty = min(100, PWM_Duty + 1)
                p1.ChangeDutyCycle(PWM_Duty)
                print(f"speed up: {PWM_Duty}%")
            elif command == "d":
                PWM_Duty = max(0, PWM_Duty - 1)
                p1.ChangeDutyCycle(PWM_Duty)
                print(f"speed down: {PWM_Duty}%")
            elif command == "quit":
                break
        except EOFError:
            break
        except Exception as e:
            print(f"명령 처리 오류: {e}")

except Exception as e:
    print(f"오류 발생: {e}")
    sys.exit(1)
except KeyboardInterrupt:
    print("모터 정지")
    GPIO.cleanup()
`, strconv.Itoa(currentDuty))

	// stdin 파이프 설정
	stdin, err := cmd.StdinPipe()
	if err != nil {
		log.Printf("stdin 파이프 설정 실패: %v", err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		log.Printf("stdout 파이프 설정 실패: %v", err)
		resetMotorState()
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		log.Printf("stderr 파이프 설정 실패: %v", err)
		resetMotorState()
		return
	}

	// 프로세스 시작
	err = cmd.Start()
	if err != nil {
		log.Printf("Python 실행 오류: %v", err)
		return
	}

	// 프로세스 저장
	motorProcess = cmd
	motorStdin = bufio.NewWriter(stdin)
	gpioInitialized = true
	log.Printf("모터 프로세스 시작됨 (PID: %d)", cmd.Process.Pid)

	// Python stdout/stderr를 로그로 출력해 문제 원인 파악
	go pipeLog(stdout, "motor-python-stdout")
	go pipeLog(stderr, "motor-python-stderr")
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
	motorMu.Lock()
	defer motorMu.Unlock()

	if !ensureMotorProcess() {
		log.Printf("모터가 시작되지 않음. motor_start 명령을 먼저 실행하세요.")
		return
	}

	// Python 프로세스에 'f' 명령 전달
	if motorStdin == nil {
		log.Printf("motorStdin이 nil입니다. 초기화 재시도 후 실패.")
		return
	}

	if _, err := motorStdin.WriteString("f\n"); err != nil {
		log.Printf("forward 명령 전달 실패: %v", err)
		resetMotorState()
		return
	}
	if err := motorStdin.Flush(); err != nil {
		log.Printf("forward flush 실패: %v", err)
		resetMotorState()
		return
	}

	log.Printf("모터 방향: forward (PWMA1=HIGH, PWMA2=LOW)")
	fmt.Println("forward")
}

func MoterStop() {
	motorMu.Lock()
	defer motorMu.Unlock()

	if !ensureMotorProcess() || motorStdin == nil {
		log.Printf("모터가 시작되지 않음. motor_start 명령을 먼저 실행하세요.")
		return
	}

	// Python 프로세스에 's' 명령 전달
	_, err := motorStdin.WriteString("s\n")
	if err != nil {
		log.Printf("stop 명령 전달 실패: %v", err)
		return
	}
	motorStdin.Flush()

	fmt.Println("stop")
}

func MoterUp() {
	motorMu.Lock()
	defer motorMu.Unlock()

	if !ensureMotorProcess() || motorStdin == nil {
		log.Printf("모터가 시작되지 않음. motor_start 명령을 먼저 실행하세요.")
		return
	}

	if currentDuty+dutyStep <= dutyMaxVal {
		currentDuty += dutyStep
		log.Printf("PWM 듀티 증가: %d%%", currentDuty)

		// Python 프로세스에 'u' 명령 전달
		_, err := motorStdin.WriteString("u\n")
		if err != nil {
			log.Printf("speed up 명령 전달 실패: %v", err)
			return
		}
		motorStdin.Flush()

		fmt.Println("up")
	} else {
		log.Printf("최대 듀티에 도달: %d%%", dutyMaxVal)
	}
}

func MoterDown() {
	motorMu.Lock()
	defer motorMu.Unlock()

	if !ensureMotorProcess() || motorStdin == nil {
		log.Printf("모터가 시작되지 않음. motor_start 명령을 먼저 실행하세요.")
		return
	}

	if currentDuty-dutyStep >= dutyMinVal {
		currentDuty -= dutyStep
		log.Printf("PWM 듀티 감소: %d%%", currentDuty)

		// Python 프로세스에 'd' 명령 전달
		_, err := motorStdin.WriteString("d\n")
		if err != nil {
			log.Printf("speed down 명령 전달 실패: %v", err)
			return
		}
		motorStdin.Flush()

		fmt.Println("down")
	} else {
		log.Printf("최소 듀티에 도달: %d%%", dutyMinVal)
	}
}

func MoterSetDuty(percent int) {
	motorMu.Lock()
	defer motorMu.Unlock()

	if !isGPIOInitialized() {
		log.Printf("GPIO가 초기화되지 않음")
		return
	}

	if percent < 0 {
		percent = 0
	} else if percent > 100 {
		percent = 100
	}

	currentDuty = percent
	log.Printf("PWM 듀티 설정: %d%%", currentDuty)
}

// MonitorLevelSensor 수위 센서 모니터링
func MonitorLevelSensor() {
	if !isGPIOInitialized() {
		if err := rpio.Open(); err != nil {
			log.Printf("GPIO 초기화 실패: %v", err)
			return
		}
		gpioInitialized = true
	}
	levelPin := rpio.Pin(1)
	levelPin.Input()
	levelPin.PullUp()

	for {
		level := levelPin.Read()
		if level == rpio.Low {
			// log.Printf("수위 정상")
		} else {
			// log.Printf("수위 낮음")
		}
		time.Sleep(1 * time.Second)
	}
}

// SensorData 센서 데이터 구조체
type SensorData struct {
	Pm10   float64
	VOC    float64
	Motion string
}

func runI2CCommand(cmdStr string) {
	log.Printf("I2C 커맨드 실행: %s", cmdStr)
	cmd := exec.Command("sh", "-c", cmdStr)
	if err := cmd.Run(); err != nil {
		log.Printf("I2C 커맨드 실행 실패: %v", err)
	}
}

var latestSensorData SensorData

// AutoSprayProcess 자동 소독 프로세스 (모터시작 → 10초 대기 → 소독실행 → 15초 대기 → 정지)
func AutoSprayProcess(sprayCommand string) {
	log.Printf("자동 소독 프로세스 시작: %s", sprayCommand)

	// 실행 중인 프로세스가 있으면 잠시 대기
	if autoSprayRunning {
		log.Printf("이전 프로세스가 실행 중입니다. 잠시 대기합니다...")
		time.Sleep(1 * time.Second)
	}

	autoSprayRunning = true
	defer func() {
		autoSprayRunning = false
		autoSprayCancel = nil // 채널 정리
		log.Printf("자동 소독 프로세스 종료: %s", sprayCommand)
	}()

	// 중단 신호용 채널 생성
	cancel := make(chan bool, 1)
	autoSprayCancel = cancel

	// 1. 모터 초기화 및 시작
	log.Printf("모터 초기화 및 시작...")
	InitMotor() // main.go와 동일한 순서로 항상 초기화 먼저
	MoterForward()

	// 2. 10초 대기 (중단 가능)
	log.Printf("60초 대기 중...")
	if !waitWithCancel(60*time.Second, cancel) {
		log.Printf("자동 소독 프로세스 중단됨 (10초 대기 중)")
		// 중단 시에도 모터 정지
		MoterStop()
		return
	}

	// 3. 소독 커맨드 실행
	log.Printf("소독 커맨드 실행: %s", sprayCommand)
	switch sprayCommand {
	case "spray_female":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x01")
	case "spray_male":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x02")
	case "spray_both":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x03")
	}

	// 4. 15초 대기 (중단 가능)
	log.Printf("60초 대기 중...")
	if !waitWithCancel(60*time.Second, cancel) {
		log.Printf("자동 소독 프로세스 중단됨 (60초 대기 중)")
		// 중단 시에도 모터 정지
		MoterStop()
		return
	}

	// 5. stop_all 실행
	log.Printf("모든 소독 중지...")
	runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x00")

	// 6. 모터 정지
	log.Printf("모터 정지...")
	MoterStop()

	log.Printf("자동 소독 프로세스 완료: %s", sprayCommand)
}

// waitWithCancel 중단 가능한 대기 함수
func waitWithCancel(duration time.Duration, cancel chan bool) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true // 정상 완료
	case <-cancel:
		return false // 중단됨
	}
}

// ControlI2C I2C 제어 함수
func ControlI2C(command string) {
	log.Println("123 = ", command)
	switch command {
	case "spray_female":
		// 실행 중인 프로세스가 있으면 먼저 중단
		if autoSprayRunning && autoSprayCancel != nil {
			log.Printf("실행 중인 자동 소독 프로세스를 중단하고 새로운 프로세스를 시작합니다.")
			autoSprayCancel <- true
		}
		// 자동 소독 프로세스 실행 (고루틴으로 비동기 처리)
		go AutoSprayProcess("spray_female")
	case "spray_male":
		// 실행 중인 프로세스가 있으면 먼저 중단
		if autoSprayRunning && autoSprayCancel != nil {
			log.Printf("실행 중인 자동 소독 프로세스를 중단하고 새로운 프로세스를 시작합니다.")
			autoSprayCancel <- true
		}
		// 자동 소독 프로세스 실행 (고루틴으로 비동기 처리)
		go AutoSprayProcess("spray_male")
	case "spray_both":
		// 실행 중인 프로세스가 있으면 먼저 중단
		if autoSprayRunning && autoSprayCancel != nil {
			log.Printf("실행 중인 자동 소독 프로세스를 중단하고 새로운 프로세스를 시작합니다.")
			autoSprayCancel <- true
		}
		// 자동 소독 프로세스 실행 (고루틴으로 비동기 처리)
		go AutoSprayProcess("spray_both")
	case "fan_female":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x04")
	case "fan_male":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x08")
	case "fan_both":
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x0C")
	case "stop_all":
		// 실행 중인 자동 프로세스가 있으면 중단
		if autoSprayRunning && autoSprayCancel != nil {
			log.Printf("실행 중인 자동 소독 프로세스를 중단합니다.")
			autoSprayCancel <- true
		}
		// I2C 명령 실행
		runI2CCommand("i2ctransfer -f -y -a 1 w2@0x11 0x10 0x00")
		// stop_all 시에도 모터 정지
		MoterStop()
	default:
		log.Printf("알 수 없는 I2C 제어 명령: %s", command)
	}
}

// UpdateSensor 센서 데이터 업데이트
func UpdateSensor(data SensorData) {
	latestSensorData = data
	log.Printf("센서 데이터 업데이트: PM10=%s, VOC=%s, Motion=%s", data.Pm10, data.VOC, data.Motion)
}

// GetLatestSensor 최신 센서 데이터 반환
func GetLatestSensor() SensorData {
	return latestSensorData
}

// ProcessSensor 센서 데이터 처리
func ProcessSensor(data SensorData) {
	log.Printf("센서 데이터 처리: PM10=%s, VOC=%s, Motion=%s", data.Pm10, data.VOC, data.Motion)
	// 센서 데이터 처리 로직 구현
}

// Cleanup 정리 함수
func Cleanup() {
	motorMu.Lock()
	defer motorMu.Unlock()

	if motorStdin != nil {
		motorStdin.WriteString("quit\n")
		motorStdin.Flush()
		motorStdin = nil
	}

	if motorProcess != nil {
		motorProcess.Process.Kill()
		motorProcess.Wait()
		motorProcess = nil
	}

	if gpioInitialized {
		rpio.Close()
		gpioInitialized = false
	}
}

// ensureMotorProcess 재시작이 필요하면 초기화 후 true/false 반환
func ensureMotorProcess() bool {
	// 호출 전에 반드시 motorMu를 잡고 있어야 한다.
	if !gpioInitialized || motorProcess == nil || motorStdin == nil {
		InitMotor()
		return gpioInitialized && motorProcess != nil && motorStdin != nil
	}
	if motorProcess.ProcessState != nil && motorProcess.ProcessState.Exited() {
		log.Printf("모터 프로세스가 종료되어 재시작합니다.")
		InitMotor()
		return gpioInitialized && motorProcess != nil && motorStdin != nil
	}
	return true
}

func resetMotorState() {
	gpioInitialized = false
	motorProcess = nil
	motorStdin = nil
}

func pipeLog(r io.Reader, tag string) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		log.Printf("[%s] %s", tag, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[%s] 스캔 오류: %v", tag, err)
	}
}
