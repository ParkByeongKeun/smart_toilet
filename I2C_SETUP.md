# 라즈베리파이 I2C 설정 가이드

## 1. i2c-tools 패키지 설치

```bash
sudo apt-get update
sudo apt-get install -y i2c-tools
```

## 2. I2C 인터페이스 활성화

```bash
# 라즈베리파이 설정 메뉴 실행
sudo raspi-config
```

메뉴에서:
- `3 Interface Options` 선택
- `I5 I2C` 선택
- `Yes`로 활성화

또는 직접 `/boot/config.txt`에 추가:
```bash
sudo nano /boot/config.txt
```

다음 줄이 있는지 확인 (없으면 추가):
```
dtparam=i2c_arm=on
```

재부팅:
```bash
sudo reboot
```

## 3. I2C 버스 확인

```bash
# I2C 버스 번호 확인 (보통 1번)
ls -l /dev/i2c*

# I2C 디바이스 스캔
sudo i2cdetect -y 1

# 또는
i2cdetect -y 1
```

## 4. 권한 설정 (sudo 없이 사용하려면)

```bash
# i2c 그룹에 사용자 추가
sudo usermod -a -G i2c $USER

# udev 규칙 추가 (선택사항)
sudo nano /etc/udev/rules.d/99-i2c.rules
```

다음 내용 추가:
```
KERNEL=="i2c-[0-9]*", GROUP="i2c", MODE="0664"
```

```bash
sudo udevadm control --reload-rules
sudo udevadm trigger
```

로그아웃 후 다시 로그인하거나 재부팅.

## 5. 테스트

```bash
# 직접 명령 실행 테스트
i2ctransfer -f -y -a 1 w2@0x11 0x10 0x01

# 또는 sudo로
sudo i2ctransfer -f -y -a 1 w2@0x11 0x10 0x01
```

## 6. 프로그램에서 sudo 없이 사용하려면

현재 코드는 자동으로 sudo로 재시도하도록 수정되어 있습니다.
로그에서 어떤 명령이 성공하는지 확인하세요.







