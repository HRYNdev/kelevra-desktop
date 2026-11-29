package avtorezhim

import (
	"context"
	"errors"
	"testing"
)

// ПК 01-6 после сна (журналы 18.10–28.11.2026): «шлюзы 00:00:00:00:00:00 —
// не домашний» и «шлюзы 02:00:00:00:51:00 — не домашний» (Wi-Fi ещё без
// соседа), туннель вверх, через 1–3 с роутер виден — туннель вниз.

func TestNulevoyMakNeNomer(t *testing.T) {
	if !nulevoyMak([]byte{0, 0, 0, 0, 0, 0}) {
		t.Fatal("нули — не номер шлюза")
	}
	if nulevoyMak([]byte{0x80, 0xaf, 0xca, 0x82, 0x17, 0x91}) {
		t.Fatal("настоящий номер принят за нули")
	}
}

func TestItogChteniya(t *testing.T) {
	if _, err := itogChteniya(nil, []string{"шлюз: нули"}); err == nil {
		t.Fatal("ни одного номера — обязана быть ошибка")
	}
	maki, err := itogChteniya([]string{"02:00:00:00:51:00"}, []string{"шлюз 192.168.1.1: нули"})
	var nepolno *NeVseShlyuzy
	if !errors.As(err, &nepolno) || len(maki) != 1 {
		t.Fatalf("часть шлюзов не прочитана: номера %v, ошибка %v — хочу номера и NeVseShlyuzy", maki, err)
	}
	if maki, err := itogChteniya([]string{"80:af:ca:82:17:91"}, nil); err != nil || len(maki) != 1 {
		t.Fatalf("все прочитаны: %v, %v", maki, err)
	}
}

func TestVerdiktPoShlyuzam(t *testing.T) {
	dom := []string{"80:af:ca:82:17:91"}
	sluchai := []struct {
		imya         string
		maki         []string
		nepolno      bool
		reshen, doma bool
	}{
		{"все прочитаны, домашний есть", []string{"02:00:00:00:51:00", "80:af:ca:82:17:91"}, false, true, true},
		{"все прочитаны, домашнего нет", []string{"50:ff:20:e5:43:75"}, false, true, false},
		{"часть молчит, домашний среди прочитанных", []string{"80:af:ca:82:17:91"}, true, true, true},
		{"часть молчит, домашнего нет — не решено", []string{"02:00:00:00:51:00"}, true, false, false},
	}
	for _, c := range sluchai {
		reshen, doma := VerdiktPoShlyuzam(c.maki, c.nepolno, dom)
		if reshen != c.reshen || doma != c.doma {
			t.Errorf("%s: решено=%v дома=%v, хочу %v/%v", c.imya, reshen, doma, c.reshen, c.doma)
		}
	}
}

// Чужой шлюз прочитан, домашний Wi-Fi ещё нет — номерам не верим, заход идёт
// по DNS (после сна DNS молчит → «не знаю», туннель не трогается).
func TestZahodNeVyhoditVneDomaPoChastiShlyuzov(t *testing.T) {
	sprosili := false
	a := &Avtorezhim{
		Dns:       zondMolchit{sprosili: &sprosili},
		Zadvizhka: NovayaZadvizhka(Doma),
		MakiShlyuzovFunc: func() ([]string, error) {
			return []string{"02:00:00:00:51:00"}, &NeVseShlyuzy{Bedy: []string{"шлюз 192.168.1.1: нули"}}
		},
	}
	n, izm, sost := a.Zahod(context.Background(), true, true)
	if n.ShlyuzOpoznan {
		t.Fatalf("наблюдение %+v — шлюз не может быть опознан по части номеров без домашнего", n)
	}
	if !sprosili {
		t.Fatal("номера не решили вопрос, а DNS так и не спросили")
	}
	if izm || sost != Doma {
		t.Fatalf("обстановка %v (сменилась %v) — хочу прежнюю «дома»: молчание после сна не повод поднимать туннель", sost, izm)
	}
}

func TestZahodDomaPoChastiShlyuzov(t *testing.T) {
	sprosili := false
	a := &Avtorezhim{
		Dns:       zondDns{doma: false, sprosili: &sprosili},
		Zadvizhka: NovayaZadvizhka(Neizvestno),
		MakiShlyuzovFunc: func() ([]string, error) {
			return []string{"80:af:ca:82:17:91"}, &NeVseShlyuzy{Bedy: []string{"шлюз 26.0.0.1: нули"}}
		},
	}
	n, _, sost := a.Zahod(context.Background(), true, true)
	if !n.ShlyuzOpoznan || !n.ShlyuzDoma || sost != Doma || sprosili {
		t.Fatalf("наблюдение %+v, обстановка %v, DNS спрошен %v — домашний среди прочитанных решает сам", n, sost, sprosili)
	}
}

// zondMolchit — резолвер не ответил ни на один домен (сеть после сна).
type zondMolchit struct{ sprosili *bool }

func (z zondMolchit) DomaPoDns(context.Context) (bool, error) {
	*z.sprosili = true
	return false, errors.New("ни один контрольный домен не ответил")
}
