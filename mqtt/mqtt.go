// mqtt/mqtt.go
package mqtt

import (
	"crypto/tls"
	"fmt"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func InitMQTT(broker string, clientID string, username string, password string, tlsConfig *tls.Config) (mqtt.Client, error) {
	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(clientID).
		SetUsername(username).
		SetPassword(password).
		SetDefaultPublishHandler(func(client mqtt.Client, msg mqtt.Message) {
			fmt.Printf("Unexpected message: %s\n", msg.Payload())
		}).
		SetConnectionLostHandler(func(client mqtt.Client, err error) {
			fmt.Printf("MQTT 연결 끊김: %v\n", err)
		})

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
