// mqtt/mqtt.go
package mqtt

import (
	"crypto/tls"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func isLocalMQTT1883(broker string) bool {
	u, err := url.Parse(broker)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" && (u.Scheme == "tcp" || u.Scheme == "mqtt") {
		port = "1883"
	}
	if port != "1883" {
		return false
	}
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// InitMQTT MQTT 클라이언트 초기화 (자동 재연결 및 재구독 지원)
func InitMQTT(broker string, clientID string, username string, password string, tlsConfig *tls.Config, onReconnect func(mqtt.Client)) (mqtt.Client, error) {
	quiet := isLocalMQTT1883(broker)

	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(clientID).
		SetUsername(username).
		SetPassword(password).
		SetDefaultPublishHandler(func(client mqtt.Client, msg mqtt.Message) {
			if quiet {
				return
			}
			fmt.Printf("Unexpected message: %s\n", msg.Payload())
		}).
		SetConnectionLostHandler(func(client mqtt.Client, err error) {
			if quiet {
				return
			}
			log.Printf("MQTT 연결 끊김: %v (자동 재연결 시도 중...)\n", err)
		}).
		SetOnConnectHandler(func(client mqtt.Client) {
			if !quiet {
				log.Printf("MQTT 연결 성공: %s (재구독 중...)\n", clientID)
			}
			if onReconnect != nil {
				onReconnect(client)
			}
		}).
		SetAutoReconnect(true).                              // 자동 재연결 활성화
		SetMaxReconnectInterval(10 * time.Second).           // 최대 재연결 간격
		SetConnectTimeout(10 * time.Second).                 // 연결 타임아웃
		SetPingTimeout(10 * time.Second).                    // Ping 타임아웃
		SetKeepAlive(30 * time.Second).                      // KeepAlive 간격
		SetCleanSession(false)                               // CleanSession false로 설정하여 재연결 시 세션 유지

	if tlsConfig != nil {
		opts.SetTLSConfig(tlsConfig)
	}

	client := mqtt.NewClient(opts)
	token := client.Connect()
	if !token.WaitTimeout(10 * time.Second) {
		return client, fmt.Errorf("MQTT 연결 타임아웃 (10초): %s", broker)
	}
	if err := token.Error(); err != nil {
		return client, err
	}
	return client, nil
}

// InitMQTTWithRetry MQTT 클라이언트 초기화 (초기 연결 실패 시 백그라운드 재시도, 지수 백오프)
func InitMQTTWithRetry(broker string, clientID string, username string, password string, tlsConfig *tls.Config, onReconnect func(mqtt.Client)) mqtt.Client {
	quiet := isLocalMQTT1883(broker)
	backoff := 5 * time.Second
	const maxBackoff = 60 * time.Second

	for {
		client, err := InitMQTT(broker, clientID, username, password, tlsConfig, onReconnect)
		if err == nil && client != nil && client.IsConnected() {
			if !quiet {
				log.Printf("MQTT 초기 연결 성공: %s", broker)
			}
			return client
		}
		if !quiet {
			log.Printf("MQTT 초기 연결 실패: %s, %v, %v 후 재시도", broker, err, backoff)
		}
		if client != nil {
			client.Disconnect(0)
		}
		time.Sleep(backoff)
		if backoff < maxBackoff {
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func Subscribe(client mqtt.Client, topic string, qos byte, handler mqtt.MessageHandler) error {
	token := client.Subscribe(topic, qos, handler)
	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("MQTT 구독 타임아웃: %s", topic)
	}
	return token.Error()
}

func Publish(client mqtt.Client, topic string, qos byte, retained bool, payload string) error {
	token := client.Publish(topic, qos, retained, payload)
	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("MQTT 발행 타임아웃")
	}
	return token.Error()
}
