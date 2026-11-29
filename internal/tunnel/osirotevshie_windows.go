//go:build windows

package tunnel

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// klassSeti — GUID_DEVCLASS_NET (devguid.h): в golang.org/x/sys v0.15 не объявлен.
var klassSeti = windows.GUID{Data1: 0x4d36e972, Data2: 0xe325, Data3: 0x11ce,
	Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}

// UbratOsirotevshie — убрать не подключённые устройства Wintun наших имён
// (см. шапку osirotevshie.go). ubrany — коды экземпляров убранных; err —
// первая беда (перечислить не вышло или одно не убралось). Нужны права
// администратора — служба работает от SYSTEM.
func UbratOsirotevshie(imena []string) (ubrany []string, err error) {
	if len(imena) == 0 {
		return nil, nil
	}
	// Флаги 0 — без DIGCF_PRESENT: нужны и не подключённые устройства.
	spisok, err := windows.SetupDiGetClassDevsEx(&klassSeti, "", 0, 0, 0, "")
	if err != nil {
		return nil, fmt.Errorf("SetupDiGetClassDevsEx: %w", err)
	}
	defer spisok.Close()

	var ustroystva []Ustroystvo
	dannye := map[string]*windows.DevInfoData{}
	for i := 0; ; i++ {
		d, e := spisok.EnumDeviceInfo(i)
		if e != nil {
			break // ERROR_NO_MORE_ITEMS — конец списка; иное — тоже не крутиться вечно
		}
		id, e := spisok.DeviceInstanceID(d)
		if e != nil || !strings.HasPrefix(strings.ToUpper(id), prefiksWintun) {
			continue
		}
		var status, problema uint32
		// Не подключённое (phantom) устройство отвечает CR_NO_SUCH_DEVINST.
		// Любой другой ответ, в том числе непонятная ошибка, — считаем
		// подключённым: лучше не убрать сироту, чем снести живой адаптер.
		e = windows.CM_Get_DevNode_Status(&status, &problema, d.DevInst, 0)
		podklyucheno := !errors.Is(e, windows.CR_NO_SUCH_DEVINST)
		ustroystva = append(ustroystva, Ustroystvo{ID: id, Podklyucheno: podklyucheno})
		dannye[strings.ToUpper(id)] = d
	}

	for _, u := range VybratOsirotevshie(ustroystva, imena) {
		d := dannye[strings.ToUpper(u.ID)]
		parametry := windows.RemoveDeviceParams{
			ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_REMOVE),
			Scope:              windows.DI_REMOVEDEVICE_GLOBAL,
		}
		if e := spisok.SetClassInstallParams(d, &parametry.ClassInstallHeader, uint32(unsafe.Sizeof(parametry))); e != nil {
			if err == nil {
				err = fmt.Errorf("%s: SetupDiSetClassInstallParams: %w", u.ID, e)
			}
			continue
		}
		if e := spisok.CallClassInstaller(windows.DIF_REMOVE, d); e != nil {
			if err == nil {
				err = fmt.Errorf("%s: DIF_REMOVE: %w", u.ID, e)
			}
			continue
		}
		ubrany = append(ubrany, u.ID)
	}
	return ubrany, err
}
