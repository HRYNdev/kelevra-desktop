package tunnel

import "testing"

// GUID сверены с живыми устройствами ПК 01-6 (Get-PnpDevice, 29.11.2026):
// SWD\WINTUN\{CEA77FA3-…} и {EBEBC71C-…} — tun125 и tun127.
func TestGuidAdapteraKakUYadra(t *testing.T) {
	for imya, hochu := range map[string]string{
		"tun125": "{CEA77FA3-9077-6E7A-9571-965F591CAF79}",
		"tun127": "{EBEBC71C-5A8D-1B32-A659-7C46F35D194C}",
	} {
		if got := GuidAdaptera(imya); got != hochu {
			t.Errorf("%s: %s, хочу %s", imya, got, hochu)
		}
	}
}

func TestNashiImena(t *testing.T) {
	imena := NashiImena("tun125")
	if len(imena) != 1+zapasnyhImyon || imena[0] != "tun125" || imena[1] != "tun126" || imena[len(imena)-1] != "tun133" {
		t.Fatalf("наши имена %v", imena)
	}
	if NashiImena(" ") != nil {
		t.Fatal("пустое имя — своих устройств нет")
	}
}

func TestVybratOsirotevshie(t *testing.T) {
	ustroystva := []Ustroystvo{
		// Сироты наших имён — убрать (регистр кода не важен).
		{ID: `SWD\WINTUN\{CEA77FA3-9077-6E7A-9571-965F591CAF79}`, Podklyucheno: false},
		{ID: `swd\wintun\{ebebc71c-5a8d-1b32-a659-7c46f35d194c}`, Podklyucheno: false},
		// Наше, но подключено — его может держать живое ядро: не трогать.
		{ID: `SWD\WINTUN\` + GuidAdaptera("tun126"), Podklyucheno: true},
		// Чужой Wintun (WireGuard и т. п.), не подключён — не наш.
		{ID: `SWD\WINTUN\{11111111-2222-3333-4444-555555555555}`, Podklyucheno: false},
		// Не Wintun вовсе.
		{ID: `PCI\VEN_8086&DEV_2723\4&1`, Podklyucheno: false},
	}
	vybrany := VybratOsirotevshie(ustroystva, NashiImena("tun125"))
	if len(vybrany) != 2 || vybrany[0].ID != ustroystva[0].ID || vybrany[1].ID != ustroystva[1].ID {
		t.Fatalf("выбраны %v — хочу ровно две сироты tun125 и tun127", vybrany)
	}
	if v := VybratOsirotevshie(ustroystva, nil); len(v) != 0 {
		t.Fatalf("без наших имён убирать нечего, выбраны %v", v)
	}
}
