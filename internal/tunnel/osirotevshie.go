// Осиротевшие устройства Wintun: уборка перед стартом ядра.
//
// Зачем. ПК Вовы 01-6, 18–28.11.2026: после «поднял–погасил» за секунды
// следующий старт ядра падал «create adapter: Cannot create a file when that
// file already exists | open existing adapter: Element not found» — на
// tun125, и на соседних именах тоже. Замер на его машине 29.11
// (Get-PnpDevice -Class Net): два устройства SWD\WINTUN\{…} в состоянии
// CM_PROB_PHANTOM (не подключены), и их GUID — ровно GUID имён tun125 и
// tun127 по правилу ядра (ниже). Ядро создаёт адаптер с GUID, выведенным из
// имени, а устройство с таким GUID уже записано в системе — отсюда «файл уже
// существует»; адаптера при этом нет — отсюда «элемент не найден».
// net.Interfaces() такие устройства не видит вовсе (Zhivoy слеп к ним).
//
// Что убирается: только устройства Wintun с GUID НАШИХ имён (имя профиля и
// соседние, на которые уходит подбор) и только не подключённые (phantom).
// Подключённое устройство не трогается никогда: его может держать живое
// ядро, наше или прошлой копии. Чужие адаптеры (WireGuard, другие VPN) имеют
// другие GUID и в отбор не попадают.

package tunnel

import (
	"crypto/md5"
	"fmt"
	"strings"
)

// prefiksWintun — начало кода экземпляра устройства Wintun (Windows 8+,
// программное устройство SwDevice).
const prefiksWintun = `SWD\WINTUN\`

// GuidAdaptera — GUID адаптера, который ядро создаст под этим именем, в виде
// «{XXXXXXXX-XXXX-XXXX-XXXX-XXXXXXXXXXXX}».
//
// Правило ядра (sing-tun v0.8.12, tun_windows.go, generateGUIDByDeviceName):
// md5("wintun" + имя), шестнадцать байт как windows.GUID — первые три поля
// в порядке младший байт первым.
func GuidAdaptera(imya string) string {
	b := md5.Sum([]byte("wintun" + imya))
	return fmt.Sprintf("{%02X%02X%02X%02X-%02X%02X-%02X%02X-%02X%02X-%02X%02X%02X%02X%02X%02X}",
		b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6],
		b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15])
}

// NashiImena — имя из профиля и все соседние, на которые может уйти подбор
// (kandidaty): устройства только этих имён уборка считает своими.
func NashiImena(imya string) []string {
	imya = strings.TrimSpace(imya)
	if imya == "" {
		return nil
	}
	return append([]string{imya}, kandidaty(imya)...)
}

// Ustroystvo — устройство класса «сеть» глазами уборки.
type Ustroystvo struct {
	// ID — код экземпляра («SWD\WINTUN\{…}»).
	ID string
	// Podklyucheno — устройство присутствует в системе (не phantom).
	Podklyucheno bool
}

// VybratOsirotevshie — какие устройства убрать: Wintun, GUID одного из
// наших имён, не подключено. Чистая функция — отбор проверяется таблицей.
func VybratOsirotevshie(ustroystva []Ustroystvo, imena []string) []Ustroystvo {
	nashi := map[string]string{}
	for _, imya := range imena {
		nashi[strings.ToUpper(prefiksWintun+GuidAdaptera(imya))] = imya
	}
	var itog []Ustroystvo
	for _, u := range ustroystva {
		if u.Podklyucheno {
			continue
		}
		if _, nash := nashi[strings.ToUpper(strings.TrimSpace(u.ID))]; nash {
			itog = append(itog, u)
		}
	}
	return itog
}
