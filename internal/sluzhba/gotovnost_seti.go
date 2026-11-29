package sluzhba

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HRYNdev/kelevra-desktop/internal/avtorezhim"
	"github.com/HRYNdev/kelevra-desktop/internal/fizset"
)

// Готовность сети после сна.
//
// Зачем. Журналы 24–29.11.2026 (ноут 11-2, ПК 08-3): «сверка правил: машина
// проснулась, сеть появилась через 0s», а через секунду пачки «самоподъём:
// физической сети нет … A socket operation was attempted to an unreachable
// network» и тысячи «unreachable network» у ядра на direct и urltest (11-2:
// 13 пробуждений и 1241 таких отказов в одном журнале). Шлюз и адрес Wi-Fi
// Windows отдаёт сразу после сна, ещё до того, как через адаптер можно
// пройти, — признак EstShlyuz сам по себе ничего не доказывает. Доля отказов
// в записях раздувалась до 80–90 % фоновыми запросами самой службы, хотя
// человека за машиной не было.
//
// Готова — когда шлюз есть И проба мимо ядра (internal/fizset: сокет,
// привязанный к физическому адаптеру, по IP без DNS) дотянулась хоть до
// узла, хоть до общего адреса. Пока ждём — фоновые дела в сеть не ходят, а
// отказы «сеть недоступна» в записях ядра не в счёт.

// svezhestGotovnosti — сколько верить последней удачной пробе: несколько
// фоновых дел, проснувшихся разом, делят одну пробу.
const svezhestGotovnosti = 10 * time.Second

// srokProbyGotovnosti — бюджет одной пробы: круг узлов и круг общих адресов.
const srokProbyGotovnosti = 2 * fizset.SrokPoUmolchaniyu

// shagSlezhkiSna — шаг часов, по которым служба замечает сон (prosnulsya).
const shagSlezhkiSna = 5 * time.Second

// zapasBezSeti — сколько после конца ожидания отказы «сеть недоступна» ещё
// не в счёт: журнал ядра читается раз в ShagChteniyaYadra, и строки,
// написанные в ожидании, доходят до счёта позже.
var zapasBezSeti = ShagChteniyaYadra + 5*time.Second

// gotovnostSeti — общее на службу: удача последней пробы и идущие ожидания.
type gotovnostSeti struct {
	// zamokProby — одна проба за раз; кто ждал замка, берёт её итог.
	zamokProby sync.Mutex
	udacha     time.Time // под zamokProby, стенные часы

	zhdut atomic.Int32 // сколько ожиданий идёт сейчас
	konec atomic.Int64 // UnixNano конца последнего ожидания

	// Подмены для проверок; nil — настоящие.
	shlyuz func() bool
	proba  func(ctx context.Context) fizset.Rezultat
}

// setGotova — решение «сеть после сна готова»: шлюз на физическом адаптере
// есть и проба мимо ядра прошла хоть куда-то. «Узлы напрямую не отвечают»
// — тоже готова: сеть есть, узлы — дело туннеля, не ожидания.
func setGotova(estShlyuz bool, itog fizset.Itog) bool {
	return estShlyuz && itog != fizset.NetSeti
}

// otkazyBezSetiNeVSchet — правило счёта: пока идёт ожидание сети после сна
// и zapas после его конца, отказ «сеть недоступна» — не отказ туннеля.
func otkazyBezSetiNeVSchet(zhdut int32, konec, seychas time.Time, zapas time.Duration) bool {
	if zhdut > 0 {
		return true
	}
	return !konec.IsZero() && seychas.Sub(konec) < zapas
}

// setGotovaSeychas — один взгляд на готовность сети (с общей удачей).
func (s *Sluzhba) setGotovaSeychas(ctx context.Context) bool {
	if s.estSetDlyaStenda != nil {
		return s.estSetDlyaStenda()
	}
	g := &s.gotovnost
	g.zamokProby.Lock()
	defer g.zamokProby.Unlock()
	// Стенные часы (Round(0)): монотонные во сне на Windows могут стоять, и
	// удача до сна выглядела бы свежей.
	seychas := time.Now().Round(0)
	if !g.udacha.IsZero() && seychas.Sub(g.udacha) >= 0 && seychas.Sub(g.udacha) < svezhestGotovnosti {
		return true
	}
	shlyuz, proba := g.shlyuz, g.proba
	if shlyuz == nil {
		shlyuz = avtorezhim.EstShlyuz
	}
	if proba == nil {
		proba = s.fizProba
	}
	if !shlyuz() {
		return false
	}
	pctx, otmena := context.WithTimeout(ctx, srokProbyGotovnosti)
	defer otmena()
	if !setGotova(true, proba(pctx).Itog) {
		return false
	}
	g.udacha = time.Now().Round(0)
	return true
}

// zhdatSetPosleSna — ждать готовую сеть не дольше srok. Пока ждём, отказы
// «сеть недоступна» в записях ядра не в счёт (zhurnalBezSeti).
func (s *Sluzhba) zhdatSetPosleSna(ctx context.Context, srok time.Duration) (bool, time.Duration) {
	g := &s.gotovnost
	if g.zhdut.Add(1) == 1 {
		// Удача до сна ничего не говорит о сети после него.
		g.zamokProby.Lock()
		g.udacha = time.Time{}
		g.zamokProby.Unlock()
	}
	defer func() {
		g.konec.Store(time.Now().UnixNano())
		g.zhdut.Add(-1)
	}()
	nachalo := time.Now()
	zctx, otmena := context.WithTimeout(ctx, srok)
	defer otmena()
	ok := dozhdatsyaSeti(zctx, func() bool { return s.setGotovaSeychas(zctx) }, srok, shagOzhidaniyaSeti, time.After)
	return ok, time.Since(nachalo)
}

// zhdutSet — идёт ли сейчас ожидание сети после сна (фоновым делам — тоже ждать).
func (s *Sluzhba) zhdutSet() bool { return s.gotovnost.zhdut.Load() > 0 }

// zhurnalBezSeti — не считать сейчас отказы «сеть недоступна» из журнала ядра.
func (s *Sluzhba) zhurnalBezSeti() bool {
	var konec time.Time
	if n := s.gotovnost.konec.Load(); n != 0 {
		konec = time.Unix(0, n)
	}
	return otkazyBezSetiNeVSchet(s.gotovnost.zhdut.Load(), konec, time.Now(), zapasBezSeti)
}

// SleditZaSnom — свои часы на сон: проснулась машина — ждать готовую сеть.
// Отдельно от фоновых дел: у них тик раз в полчаса-четыре часа, и пробуждение
// между тиками они не замечают, а ядро и запросы людей в эти секунды пишут
// отказы.
func (s *Sluzhba) SleditZaSnom(ctx context.Context) {
	t := time.NewTicker(shagSlezhkiSna)
	defer t.Stop()
	proshlyy := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case tik := <-t.C:
			seychas := time.Now()
			posleSna := prosnulsya(proshlyy, tik, seychas, shagSlezhkiSna)
			if !posleSna {
				proshlyy = seychas
				continue
			}
			srok := s.pult.Dlitelnost("set.ozhidanie_posle_sna_s", time.Second, srokOzhidaniyaSeti)
			if ok, skolko := s.zhdatSetPosleSna(ctx, srok); ok {
				log.Printf("сон: машина проснулась, сеть готова через %s", okruglit(skolko))
			} else if ctx.Err() == nil {
				log.Printf("сон: машина проснулась, сеть не готова и через %s — дальше как есть", okruglit(skolko))
			}
			// Пока ждали, тик мог остаться в канале с давней отметкой: следующий
			// круг принял бы его за новый сон (вторая строка «готова через 0s»).
			t.Reset(shagSlezhkiSna)
			select {
			case <-t.C:
			default:
			}
			proshlyy = time.Now()
		}
	}
}
