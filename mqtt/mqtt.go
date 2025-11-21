// mqtt/mqtt.go
package mqtt

import (
	"crypto/tls"
	"fmt"
	"log"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// InitMQTT MQTT 클라이언트 초기화 (자동 재연결 및 재구독 지원)
func InitMQTT(broker string, clientID string, username string, password string, tlsConfig *tls.Config, onReconnect func(mqtt.Client)) (mqtt.Client, error) {
	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(clientID).
		SetUsername(username).
		SetPassword(password).
		SetDefaultPublishHandler(func(client mqtt.Client, msg mqtt.Message) {
			fmt.Printf("Unexpected message: %s\n", msg.Payload())
		}).
		SetConnectionLostHandler(func(client mqtt.Client, err error) {
			log.Printf("MQTT 연결 끊김: %v (자동 재연결 시도 중...)\n", err)
		}).
		SetOnConnectHandler(func(client mqtt.Client) {
			log.Printf("MQTT 연결 성공: %s (재구독 중...)\n", clientID)
			// 재연결 시 재구독 로직 실행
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
	if token := client.Connect(); token.WaitTimeout(10*time.Second) && token.Error() != nil {
		return nil, token.Error()
	}
	return client, nil
}

func Subscribe(client mqtt.Client, topic string, qos byte, handler mqtt.MessageHandler) error {
	if token := client.Subscribe(topic, qos, handler); token.WaitTimeout(10*time.Second) && token.Error() != nil {
		return token.Error()
	}
	return nil
}

func Publish(client mqtt.Client, topic string, qos byte, retained bool, payload string) error {
	token := client.Publish(topic, qos, retained, payload)
	if token.WaitTimeout(10*time.Second) && token.Error() != nil {
		return token.Error()
	}
	return nil
}
