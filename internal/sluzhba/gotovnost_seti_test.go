package sluzhba

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HRYNdev/kelevra-desktop/internal/fizset"
)

// Ноут 11-2, 24.11.2026: «сеть появилась через 0s» — шлюз и адрес есть, а
// сокет на адаптере отвечает «unreachable network». Готовность — шлюз И
// проба мимо ядра.
func TestSetGotova(t *testing.T) {
	for _, c := range []struct {
		imya   string
		shlyuz bool
		itog   fizset.Itog
		hochu  bool
	}{
		{"шлюза нет", false, fizset.SetEst, false},
		{"шлюз есть, сокет unreachable (сразу после сна)", true, fizset.NetSeti, false},
		{"шлюз есть, узел ответил", true, fizset.SetEst, true},
		{"шлюз есть, узлы молчат, общий адрес ответил", true, fizset.UzlyNedostupny, true},
	} {
		if got := setGotova(c.shlyuz, c.itog); got != c.hochu {
			t.Errorf("%s: %v, хочу %v", c.imya, got, c.hochu)
		}
	}
}

func TestOtkazyBezSetiNeVSchet(t *testing.T) {
	t0 := time.Date(2026, 11, 24, 9, 47, 58, 0, time.UTC)
	zapas := 15 * time.Second
	for _, c := range []struct {
		imya    string
		zhdut   int32
		konec   time.Time
		seychas time.Time
		hochu   bool
	}{
		{"сна не было", 0, time.Time{}, t0, false},
		{"идёт ожидание", 1, time.Time{}, t0, true},
		{"ожидание только что кончилось — строки ещё доходят", 0, t0, t0.Add(10 * time.Second), true},
		{"после ожидания прошло больше запаса", 0, t0, t0.Add(20 * time.Second), false},
	} {
		if got := otkazyBezSetiNeVSchet(c.zhdut, c.konec, c.seychas, zapas); got != c.hochu {
			t.Errorf("%s: %v, хочу %v", c.imya, got, c.hochu)
		}
	}
}

// Ожидание: пока проба «нет сети» — не готова; готова — дальше без ожидания;
// во время ожидания отказы «сеть недоступна» не в счёт и фоновые дела ждут.
func TestZhdatSetPosleSnaDelitProbu(t *testing.T) {
	staryyShag := shagOzhidaniyaSeti
	shagOzhidaniyaSeti = 5 * time.Millisecond
	t.Cleanup(func() { shagOzhidaniyaSeti = staryyShag })

	s := &Sluzhba{}
	var prob atomic.Int32
	var vidnoBezSeti, vidnoZhdut atomic.Bool
	s.gotovnost.shlyuz = func() bool { return true }
	s.gotovnost.proba = func(context.Context) fizset.Rezultat {
		if s.zhurnalBezSeti() {
			vidnoBezSeti.Store(true)
		}
		if s.zhdutSet() {
			vidnoZhdut.Store(true)
		}
		// Первая проба — когда ждут оба: иначе второй мог бы прийти уже
		// после конца первого ожидания, и общей пробы не было бы.
		for i := 0; i < 200 && s.gotovnost.zhdut.Load() < 2; i++ {
			time.Sleep(5 * time.Millisecond)
		}
		if prob.Add(1) < 3 {
			return fizset.Rezultat{Itog: fizset.NetSeti}
		}
		return fizset.Rezultat{Itog: fizset.SetEst}
	}
	// Двое ждут разом (два фоновых дела проснулись вместе).
	var wg sync.WaitGroup
	itogi := make([]bool, 2)
	for i := range itogi {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			itogi[i], _ = s.zhdatSetPosleSna(context.Background(), 5*time.Second)
		}(i)
	}
	wg.Wait()
	if !itogi[0] || !itogi[1] {
		t.Fatalf("сеть стала готова, а ожидание вернуло %v", itogi)
	}
	if n := prob.Load(); n != 3 {
		t.Fatalf("проб %d, хочу 3: после удачи второй ждущий берёт её, а не пробует сам", n)
	}
	if !vidnoBezSeti.Load() || !vidnoZhdut.Load() {
		t.Fatal("во время ожидания отказы «сеть недоступна» обязаны быть не в счёт, а фоновые дела — ждать")
	}
	if s.zhdutSet() {
		t.Fatal("ожидание кончилось, а служба всё ещё «ждёт сеть»")
	}
}

func TestZhdatSetPosleSnaPotolok(t *testing.T) {
	staryyShag := shagOzhidaniyaSeti
	shagOzhidaniyaSeti = 5 * time.Millisecond
	t.Cleanup(func() { shagOzhidaniyaSeti = staryyShag })

	s := &Sluzhba{}
	s.gotovnost.shlyuz = func() bool { return true }
	s.gotovnost.proba = func(context.Context) fizset.Rezultat { return fizset.Rezultat{Itog: fizset.NetSeti} }
	nachalo := time.Now()
	ok, _ := s.zhdatSetPosleSna(context.Background(), 50*time.Millisecond)
	if ok {
		t.Fatal("сети нет, а ожидание сказало «готова»")
	}
	if proshlo := time.Since(nachalo); proshlo > 2*time.Second {
		t.Fatalf("ожидание шло %s при потолке 50 мс", proshlo)
	}
}

// Сон заметила служба, а не само дело: дело на штатном тике тоже сперва ждёт.
func TestDeloZhdyotSetPokaSluzhbaZhdyot(t *testing.T) {
	st := novyyStendDela(t)
	var zhdali atomic.Int32
	popytki := make(chan int, 10)
	var schyot atomic.Int32
	d := st.delo(func(context.Context) error {
		popytki <- int(schyot.Add(1))
		return nil
	})
	var neGotova atomic.Bool
	neGotova.Store(true)
	d.setNeGotova = neGotova.Load
	d.zhdatSet = func(context.Context) (bool, time.Duration) {
		zhdali.Add(1)
		neGotova.Store(false)
		return true, time.Second
	}
	start := st.seychas()
	zapustit(t, d)
	st.postavitChasy(start.Add(time.Hour))
	st.tiki <- start.Add(time.Hour) // штатный тик, не после сна
	zhdatPopytku(t, popytki, 1)
	st.postavitChasy(start.Add(2 * time.Hour))
	st.tiki <- start.Add(2 * time.Hour)
	zhdatPopytku(t, popytki, 2)
	if n := zhdali.Load(); n != 1 {
		t.Fatalf("ждали сеть %d раз, хочу 1: только пока служба её ждёт", n)
	}
}

// Пока служба ждёт сеть после сна, «unreachable network» по IPv4 — не отказ
// туннеля; иные отказы считаются как всегда.
func TestOtkazBezSetiNeVSchetPosleSna(t *testing.T) {
	n := nablyudatelDlyaProverki(t, nil)
	bezSeti := true
	n.bezSeti = func() bool { return bezSeti }
	nedostupna := "+0500 2026-11-24 09:48:01 ERROR [1 1ms] connection: open connection to 77.88.8.8:443 using outbound/direct[direct]: dial tcp 77.88.8.8:443: connectex: A socket operation was attempted to an unreachable network."
	taymaut := "+0500 2026-11-24 09:48:02 ERROR [1 1ms] connection: open connection to 77.88.8.8:443 using outbound/direct[direct]: dial tcp 77.88.8.8:443: i/o timeout"

	n.uchest(nedostupna)
	n.uchest(taymaut)
	if n.otkazy != 1 || n.kody["set_nedostupna"] != 0 || n.kody["taymaut"] != 1 {
		t.Fatalf("в ожидании сети: отказов %d, коды %v — хочу один «taymaut»", n.otkazy, n.kody)
	}
	bezSeti = false
	n.uchest(nedostupna)
	if n.otkazy != 2 || n.kody["set_nedostupna"] != 1 {
		t.Fatalf("сеть готова: отказов %d, коды %v — «сеть недоступна» снова в счёт", n.otkazy, n.kody)
	}
}
