// Пакет avtorezhim определяет, где сейчас ноутбук — дома или нет, — чтобы
// потом (не в этом срезе, см. ниже) переключать между лёгким и полным VPN.
//
// Дома обход блокировок уже делает роутер, конфликтовать полному туннелю
// не с чем, но держать его поднятым — лишняя обёртка поверх обёртки. Вне
// дома нужен полный туннель. Устройство перенесено с телефонного клиента
// (Kotlin, kbox_push/app/src/main/java/io/nekohasekai/sfa/bg/AutoMode.kt,
// AutoModeGate.kt, HomeSign.kt) — там оно обкатано и там же взяты все числа
// и решения ниже, с явной пометкой, где перенос упрощён.
//
// Три опоры устройства, все три перенесены:
//  1. DNS-отпечаток дома ([DnsZond]): свой роутер подменяет заблокированные
//     домены на адрес из диапазона 198.18.0.0/15, и подмена на ≥2 из 3
//     контрольных доменов — надёжный признак «мы за своим роутером».
//  2. Прямая проверка трафика ([PryamoyZond]): DNS-признак говорит только
//     «отвечает домашний резолвер», а не «наружу проходит трафик» — в сети
//     с белым списком (например, гостевой Wi-Fi с ограничениями) резолвер
//     может быть тот же, а трафик наружу не пройдёт. Домом считаем только
//     то, что доказано обоими признаками разом (см. [Reshit]).
//  3. Гистерезис на [Podtverzhdeniy] подтверждений подряд ([Zadvizhka]):
//     одиночное наблюдение не повод дёргать VPN — DNS на свежем Wi-Fi может
//     ответить через раз, прямая проба — потерять один пакет.
//
// Что сознательно НЕ перенесено в этот срез (см. TODO на местах):
//   - NetworkModeDetector / подсказка «белый список», которая в телефонном
//     клиенте отдельно запрещает признавать дом при определённых сетях;
//   - собственно переключение туннеля (internal/proksi, internal/sluzhba) —
//     задача прямо требует не трогать это в этом заходе, здесь только
//     распознавание обстановки и его тесты.
//
// Привязка DNS-запроса к конкретному сетевому адаптеру (на Android для
// этого есть Network-объект) на Windows тоже есть: [SetevoyAdapter] узнаёт
// у ОС (GetAdaptersAddresses) DNS-сервер и локальный IP физического
// адаптера, а [DnsZond] с заполненными AdresResolvera/LokalnyAdres спрашивает
// именно его, минуя системный путь. Это и снимает слепоту зондов в
// TUN-режиме — см. Nablyudeniye.ZondSlep и Avtorezhim.Zahod ниже.
package avtorezhim

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// Sostoyanie — в какой сети сейчас ноутбук с точки зрения авторежима.
type Sostoyanie int

const (
	// Neizvestno — ещё не смотрели, либо сети физически нет: решать не на чем.
	Neizvestno Sostoyanie = iota

	// Doma — за своим роутером: обход уже делает он, полный туннель не нужен.
	Doma

	// VneDoma — не дома (или не удалось доказать обратное): нужен полный туннель.
	VneDoma
)

func (s Sostoyanie) String() string {
	switch s {
	case Doma:
		return "дома"
	case VneDoma:
		return "вне дома"
	default:
		return "неизвестно"
	}
}

// Nablyudeniye — что зонды увидели за один заход. Отдельный тип от
// [Sostoyanie]: наблюдение — это сырые факты, решение по ним считает [Reshit].
type Nablyudeniye struct {
	// EstSet — физическая сеть вообще есть (адаптер поднят, не «нет Wi-Fi и кабеля»).
	EstSet bool

	// ZondSlep — зонды в этот заход мерили не физическую сеть, а наш же
	// туннель, и верить им нельзя НИ В ОДНУ сторону.
	//
	// Почему так. Домашний отпечаток — это подмена контрольных доменов на
	// адрес из 198.18.0.0/15 (см. fakeIPPervyy/fakeIPPosledniy). Ровно этот
	// диапазон стоит в боевом профиле у нашего же ядра
	// (dns.servers[fakeip].inet4_range = 198.18.0.0/15), и youtube.com с
	// discord.com — два из трёх контрольных доменов при Nuzhno=2 — входят в
	// списки, которые ядро в fakeip и заворачивает (rule_set youtube,
	// discord). Значит при поднятом туннеле DNS-зонд, спрошенный системным
	// путём, видит подмену не роутера, а нашу собственную, а прямой зонд
	// ходит наружу ЧЕРЕЗ туннель и, понятно, проходит. Без лечения итог
	// такой: вне дома авторежим решает «дома» и САМ ОПУСКАЕТ защиту, потом
	// зонд (уже честный) говорит «вне дома», защита поднимается — и так по
	// кругу.
	//
	// Лечение — [SetevoyAdapter] плюс DnsZond.AdresResolvera: если у
	// физического адаптера получилось узнать приватный DNS-сервер, зонд
	// спрашивает ЕГО напрямую (в обход туннеля, см. dns_zond.go), и
	// ZondSlep не ставится — заход честный, см. Avtorezhim.Zahod. Слепота
	// остаётся только на случай, когда адрес адаптера узнать не вышло
	// (или он не приватный — подозрительно похоже на подмену) — тогда
	// решает даже не наш код, а чужой список правил с сервера подписки, и
	// довериться зонду нельзя.
	ZondSlep bool

	// DnsPriznakDoma — DNS-зонд насчитал подмену на ≥2 из 3 контрольных
	// доменов, ИЛИ этот заход не подтвердил подмену, но признак ещё стоит
	// по памяти (см. PriznakPamyat, перенос HomeSign.stands с телефона).
	// Значение осмысленно, ТОЛЬКО пока DnsMolchit == false: при молчащем
	// резолвере здесь false просто потому, что считать было нечего, а не
	// потому, что посчитали и вышло «не дома».
	DnsPriznakDoma bool

	// DnsMolchit — резолвер не ответил НИ НА ОДИН контрольный домен, то есть
	// измерения не было вовсе (DnsZond.DomaPoDns вернул ошибку — единственный
	// её случай, см. dns_zond.go: otvetili == 0).
	//
	// Это отдельный факт, а не оттенок DnsPriznakDoma, и вот почему. Разбор
	// аварии на телефоне хозяина 28.08 (приборный, не по памяти): телефон
	// роумит между репитером и роутером, старая точка держит его ассоциацию
	// до 480 секунд, и всё это время резолвер молчит 4-7 минут ПРИ ЖИВОМ
	// интернете. Раньше это молчание превращалось в DnsPriznakDoma=false,
	// Reshit по !DnsPriznakDoma отдавал VneDoma — и авторежим поднимал
	// туннель посреди домашней сети, откуда потом сам же и выбирался.
	// Молчание резолвера — это «не знаю», а не «не дома»: см. Reshit, где
	// оно даёт Neizvestno, и Zadvizhka.Predlozhit, где Neizvestno нарочно не
	// пускают вперёд по доверию.
	//
	// Тот же приём, что HostAnswer.Silent в телефонном AutoMode.kt: молчание
	// не считается ни за, ни против. Здесь оно доведено до решения, а не
	// теряется по дороге.
	DnsMolchit bool

	// TrafikPryamoy — прямая проверка трафика.
	// nil — не проверяли (в том числе: DNS уже сказал «не дома», проверять незачем)
	// или проверить не вышло (имя не резолвится — это тоже «не узнали», а не отказ).
	// *false — проверили, наружу не прошло. *true — проверили, прошло.
	TrafikPryamoy *bool

	// ShlyuzOpoznan — аппаратный номер шлюза физической сети прочитан.
	//
	// Это ГЛАВНЫЙ признак, и он старше всех DNS-полей выше: номер шлюза
	// берётся с канального уровня, куда наш туннель не дотягивается, тогда
	// как DNS-отпечаток меряет поведение сети и ломается и от туннеля, и от
	// роуминга (см. MakiShlyuzov — там оба замера). Прочитали номер — вопрос
	// «дома ли» закрыт, и DNS в этот заход не спрашивается вовсе.
	//
	// false значит «прочитать не вышло» (сеть только что сменилась, ARP ещё
	// пуст, шлюза нет вовсе) — тогда решают прежние DNS-поля.
	ShlyuzOpoznan bool

	// ShlyuzDoma — прочитанный номер шлюза совпал с домашним
	// ([EstDomashniyShlyuz]). Осмысленно, только пока ShlyuzOpoznan.
	ShlyuzDoma bool
}

// Reshit — вердикт «дома ли» по одному заходу. Вынесена без единого
// обращения к сети или Windows нарочно: главное правило — «DNS-признак без
// подтверждённого трафика домом не считается» — обязано проверяться тестом,
// а не пересказом (тот же приём, что decide()/homeVerdict() в AutoMode.kt).
func Reshit(n Nablyudeniye) Sostoyanie {
	switch {
	case !n.EstSet:
		return Neizvestno
	case n.ShlyuzOpoznan:
		// Шлюз опознан — этого достаточно, и спорить с ним нечему: DNS-поля
		// ниже отвечают на тот же вопрос менее надёжным способом.
		if n.ShlyuzDoma {
			return Doma
		}
		return VneDoma
	case n.ZondSlep:
		// Мерили собственный туннель. Неизвестность здесь честнее любой
		// догадки: молчим и не трогаем защиту, которая уже поднята.
		return Neizvestno
	case n.DnsMolchit:
		// Резолвер не ответил ни на один домен (см. Nablyudeniye.DnsMolchit):
		// измерения не было. Неизвестность здесь — не осторожность, а
		// единственный честный вывод: домашний роумингом онемевший резолвер
		// (авария 28.08) выглядит ровно так же, как чужая сеть без DNS, и
		// решать по такому наблюдению нельзя НИ В ОДНУ сторону. Обстановку
		// оставляем ту, что была: колбэк службы (avtorezhimKolbek) на
		// Neizvestno не делает ничего.
		return Neizvestno
	case !n.DnsPriznakDoma:
		// Резолвер ОТВЕТИЛ, и в ответе нет домашней подмены — честное «не
		// дома». Этот случай правкой 31.08 не тронут ни на йоту.
		return VneDoma
	case n.TrafikPryamoy != nil && *n.TrafikPryamoy:
		return Doma
	default:
		// DNS отвечает подменой, а трафик либо не подтверждён, либо не
		// проверялся — безопасный дефолт: полный туннель. Ошибиться в эту
		// сторону дёшево (туннель работает и там, где не обязателен),
		// ошибиться в другую значит выключить VPN там, где он нужен.
		return VneDoma
	}
}

// DnsProver — то, что умеет [DnsZond]. Интерфейс — чтобы [Avtorezhim] можно
// было прогнать тестом на подставном зонде, без единого сетевого запроса.
type DnsProver interface {
	DomaPoDns(ctx context.Context) (bool, error)
}

// TrafikProver — то, что умеет [PryamoyZond].
type TrafikProver interface {
	Proshel(ctx context.Context) (izmereno bool, proshel bool)
}

// Avtorezhim собирает зонды и задвижку в один заход. Про смену сети наружу
// не спрашивает сам — вызывающая сторона зовёт [Avtorezhim.Zahod] по своему
// сигналу (ритм или [Sledchik.Sobytiya]); здесь же только логика одного захода.
type Avtorezhim struct {
	Dns       DnsProver
	Trafik    TrafikProver
	Zadvizhka *Zadvizhka

	// Priznak — память DNS-признака дома между заходами (см.
	// [PriznakPamyat]). nil — памяти нет, поведение как до переноса этого
	// куска: признак дома живёт ровно один заход.
	Priznak *PriznakPamyat

	// TunnelPodnyat — стоит ли сейчас наш туннель на пути зондов. nil значит
	// «не стоит» (так собран Novyy: сам по себе пакет про ядро ничего не
	// знает, признак приносит служба — internal/sluzhba).
	// Когда возвращает true, заход пробует узнать DNS-адрес физического
	// адаптера (см. SetevoyAdres) и спросить его напрямую — обычный Dns
	// (системный резолвер) в этот заход НЕ спрашивается вовсе, он видел бы
	// наш же туннель. Если адрес узнать не вышло вовсе, заход целиком слепой
	// (см. Nablyudeniye.ZondSlep) — платить сетевым запросом за заведомо
	// негодный ответ незачем. Приватность адреса больше не блокирует запрос
	// (см. adresFizicheskogoAdaptera) — публичный резолвер тоже спрашивается
	// напрямую, вердикт всё равно выносит его честный ответ.
	// Важно: в прокси-режиме признак должен быть false — системный прокси
	// зонды не уважают (net.Dialer и net.Resolver идут мимо него), так что
	// там они честны.
	TunnelPodnyat func() bool

	// DomashnieShlyuzy — аппаратные номера домашних шлюзов. Пусто — берётся
	// [DomashnieShlyuzyPoUmolchaniyu].
	DomashnieShlyuzy []string

	// MakiShlyuzovFunc — номера шлюзов физической сети, ВСЕ. nil — берётся
	// [MakiShlyuzov]. Поле ради теста: настоящих шлюзов на машине
	// проверяющего нет, а все исходы (совпал, не совпал, домашний вторым в
	// списке) обязаны проверяться.
	MakiShlyuzovFunc func() ([]string, error)

	// SetevoyAdres — DNS-сервер и локальный IP физического адаптера (см.
	// [SetevoyAdapter]). nil — берётся SetevoyAdapter. Поле — ради теста:
	// на этой машине настоящих Windows-адаптеров нет, а слепой сценарий
	// (адрес неизвестен) должен проверяться и без него.
	SetevoyAdres func() (dnsAdres string, lokalnyIP string, err error)

	// DnsPryamoy — фабрика DNS-зонда, привязанного к конкретному резолверу
	// (см. DnsZond.AdresResolvera/LokalnyAdres). nil — NovyyDnsZond с
	// проставленными адресами. Поле — ради теста: настоящий сетевой запрос
	// на резолвер физического адаптера тесту не нужен.
	DnsPryamoy func(adresResolvera, lokalnyAdres string) DnsProver

	// PodryadDoPrichinyN — сколько слепых заходов подряд до признания; 0 —
	// [PodryadDoPrichiny]. PamyatPriznakaD — память DNS-признака дома; 0 —
	// [PamyatPriznaka]. Оба подстраиваются пультом (internal/sluzhba).
	PodryadDoPrichinyN int
	PamyatPriznakaD    time.Duration

	// mu защищает slepyhPodryad и poslednyayaPrichinaSlepoty ниже: Zahod
	// пишет их из горутины Sluzhitel.Krutit (см. sluzhitel.go), а
	// PrichinaSlepoty читает их же по вызову HTTP-ручки /api/sostoyanie
	// (internal/sluzhba/sluzhba.go) на том же экземпляре — без замка это
	// гонка на живых данных, не только в теории (см. race_repro_test.go).
	mu sync.Mutex

	// slepyhPodryad и poslednyayaPrichinaSlepoty — учёт подряд идущих
	// слепых заходов (см. Nablyudeniye.ZondSlep) для PrichinaSlepoty:
	// единичная слепота не повод тревожить человека, а вот PodryadDoPrichiny
	// подряд — уже обстановка, в которой авторежим ничего не делает и
	// обязан в этом признаться. Любой незрячий заход (в том числе «сети
	// нет») счётчик сбрасывает — тревога только про ДЛЯЩУЮСЯ слепоту.
	slepyhPodryad              int
	poslednyayaPrichinaSlepoty string
}

// sbrositSlepotu — заход зрячий: счётчик подряд идущих слепых заходов и
// причина обнуляются. Замок держится только вокруг присваивания (см.
// предупреждение у mu) — Zahod вызывает это посреди своей логики, вложенной
// блокировки здесь и в otmetitSlepotu быть не должно.
func (a *Avtorezhim) sbrositSlepotu() {
	a.mu.Lock()
	a.slepyhPodryad = 0
	a.poslednyayaPrichinaSlepoty = ""
	a.mu.Unlock()
}

// otmetitSlepotu — заход слепой: счётчик подряд идущих слепых заходов растёт,
// причина запоминается для PrichinaSlepoty.
func (a *Avtorezhim) otmetitSlepotu(prichina string) {
	a.mu.Lock()
	a.slepyhPodryad++
	a.poslednyayaPrichinaSlepoty = prichina
	a.mu.Unlock()
}

// PrichinaSlepoty — человеческая причина того, что авторежим PodryadDoPrichiny
// заходов подряд не может понять, дома ли ноутбук, поэтому не переключает
// защиту сам. Пустая строка — рано (слепота ещё не длится достаточно) или
// слепоты нет вовсе.
func (a *Avtorezhim) PrichinaSlepoty() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	porog := PodryadDoPrichiny
	if a.PodryadDoPrichinyN > 0 {
		porog = a.PodryadDoPrichinyN
	}
	if a.slepyhPodryad < porog {
		return ""
	}
	return a.poslednyayaPrichinaSlepoty
}

// Novyy собирает авторежим с рабочими зондами по умолчанию.
func Novyy() *Avtorezhim {
	return &Avtorezhim{
		Dns:          NovyyDnsZond(),
		Trafik:       NovyyPryamoyZond(),
		Zadvizhka:    NovayaZadvizhka(Neizvestno),
		Priznak:      NovyyPriznakPamyat(),
		SetevoyAdres: SetevoyAdapter,
		DnsPryamoy:   novyyDnsZondPryamoy,
		// Главный признак дома. Ставится ТОЛЬКО здесь, как и SetevoyAdres:
		// тесты собирают Avtorezhim литералом и остаются на прежнем
		// DNS-пути, а боевой заход спрашивает шлюз первым.
		MakiShlyuzovFunc: MakiShlyuzov,
	}
}

// novyyDnsZondPryamoy — DnsZond с параметрами по умолчанию, привязанный к
// конкретному резолверу (см. DnsZond.AdresResolvera/LokalnyAdres).
func novyyDnsZondPryamoy(adresResolvera, lokalnyAdres string) DnsProver {
	z := NovyyDnsZond()
	z.AdresResolvera = adresResolvera
	z.LokalnyAdres = lokalnyAdres
	return z
}

// privatnyeSeti — 10/8, 172.16/12, 192.168/16 (RFC 1918): диапазон, в
// котором обязан лежать DNS-сервер физического адаптера дома. Публичный
// адрес на этом месте подозрителен (например, сама подмена перехватчика) —
// тот же осторожный выбор, что и «адрес неизвестен».
var privatnyeSeti = func() []*net.IPNet {
	var seti []*net.IPNet
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic(err) // константы, ошибиться тут можно только опечаткой
		}
		seti = append(seti, n)
	}
	return seti
}()

// privatnyyAdres — host из "host:port" (или голый host) лежит в одной из
// privatnyeSeti. Больше не решает, слепой ли заход (см. adresFizicheskogoAdaptera
// и правку про снятие приватности как жёсткого блокера) — приватность
// осталась просто фактом наблюдения, доверия к нему это не убавляет.
func privatnyyAdres(dnsAdres string) bool {
	host, _, err := net.SplitHostPort(dnsAdres)
	if err != nil {
		host = dnsAdres // на случай голого IP без порта
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, set := range privatnyeSeti {
		if set.Contains(ip) {
			return true
		}
	}
	return false
}

// PodryadDoPrichiny — сколько слепых заходов подряд (см. Nablyudeniye.ZondSlep)
// вещь молчит, прежде чем сказать о слепоте человеку. Единичная слепота —
// обычное дело (сеть ещё поднимается после сна), а вот три подряд — это уже
// не заминка, а обстановка, в которой автоматический режим ничего не делает
// и должен в этом признаться, а не изображать работу молча.
const PodryadDoPrichiny = 3

// Причины слепоты — то, что показывается человеку (см. Avtorezhim.PrichinaSlepoty).
// Различаются два случая: адаптер не нашёлся вовсе (в том числе — нашёлся,
// но без адреса резолвера, см. SetevoyAdapter) и адрес резолвера узнать
// удалось, но он не приватный. После снятия приватности как жёсткого
// блокера (adresFizicheskogoAdaptera опрашивает и публичный резолвер тоже)
// второй случай сам по себе больше НЕ делает заход слепым — он остаётся
// здесь как текст на случай, если приватность когда-нибудь снова станет
// условием, а не просто фактом наблюдения.
const prichinaAdapterNeNaiden = "физический сетевой адаптер не найден"

// domaSlovami — как назвать вердикт по шлюзу в журнале.
func domaSlovami(doma bool) string {
	if doma {
		return "домашний"
	}
	return "не домашний"
}

func prichinaDnsNePrivaten(dnsAdres string) string {
	return "DNS адаптера не приватный: " + dnsAdres
}

// Zahod — один заход: спрашивает зонды и предлагает наблюдение задвижке.
//
// @param estSet — сеть физически есть (спрашивается у ОС уровнем выше, см.
// Sluzhitel.SprosFizicheskoySeti / FizicheskiySetevoyAdapterPodnyat, поэтому
// параметр, а не прямой вызов отсюда).
// @param dovereno — наблюдение доверенное (см. [Zadvizhka.Predlozhit]):
// заход случился по уже доказанному сигналу смены сети ([Sledchik]), а не
// по страховочному тикеру или холостому опросу — решать это вызывающей
// стороне ([Sluzhitel]).
// Прямой трафик спрашивается, только если DNS уже дал признак дома: если
// DNS сразу говорит «не дома», трафик всё равно ничего не изменит (Reshit
// вернёт VneDoma при !DnsPriznakDoma независимо от TrafikPryamoy) — лишний
// TCP-запрос платить незачем.
func (a *Avtorezhim) Zahod(ctx context.Context, estSet bool, dovereno bool) (nablyudeniye Nablyudeniye, izmenilos bool, tekushcheye Sostoyanie) {
	if dovereno {
		// Доверенный заход — по уже доказанному сигналу смены сети (см.
		// Sledchik). На телефоне память DNS-признака ключуется объектом
		// Network (HomeSign.rememberHomeSign/homeSignAge), и смена сети
		// сама по себе делает старую память недоступной. Здесь такого
		// объекта нет — сигнал смены сети от Sledchik и есть единственный
		// маркер «сеть уже не та», поэтому стираем память им же, ДО этого
		// захода: иначе признак чужой (уже покинутой) сети мог бы
		// подсказать «дома» на новой.
		a.Priznak.Zabyt()
	}
	if !estSet {
		a.sbrositSlepotu()
		n := Nablyudeniye{EstSet: false}
		izm := a.Zadvizhka.Predlozhit(Reshit(n), dovereno)
		return n, izm, a.Zadvizhka.Tekushcheye()
	}

	// Шлюз спрашивается ПЕРВЫМ и, когда он прочитан, закрывает вопрос: ни
	// один DNS-запрос в этот заход не уходит. Так убирается целый класс бед,
	// в котором зонд мерил наш собственный туннель вместо сети вокруг.
	maki, err := a.makiShlyuzov()
	var nepolno *NeVseShlyuzy
	if errors.As(err, &nepolno) {
		if reshen, _ := VerdiktPoShlyuzam(maki, true, a.domashnieShlyuzy()); reshen {
			err = nil // домашний среди прочитанных — молчащие не важны
		} else {
			err = fmt.Errorf("прочитаны %s, домашнего среди них нет, а %w — номерам не верю", strings.Join(maki, ", "), err)
		}
	}
	if err == nil {
		doma := EstDomashniyShlyuz(maki, a.domashnieShlyuzy())
		a.sbrositSlepotu()
		// В журнал идут ВСЕ прочитанные номера, а не тот, что решил вопрос.
		// 09.09 разбор беды с Radmin VPN упёрся ровно в это: строка называла
		// один номер, и по ней нельзя было понять, видел ли авторежим
		// домашний роутер вообще. Теперь видно, из чего сделан вердикт.
		log.Printf("авторежим: шлюзы %s — %s", strings.Join(maki, ", "), domaSlovami(doma))
		n := Nablyudeniye{EstSet: true, ShlyuzOpoznan: true, ShlyuzDoma: doma}
		izm := a.Zadvizhka.Predlozhit(Reshit(n), dovereno)
		return n, izm, a.Zadvizhka.Tekushcheye()
	} else {
		// Не беда и не редкость: сразу после смены сети ARP ещё пуст. Дальше
		// работают прежние DNS-зонды, но причину пишем — без неё непонятно,
		// почему заход пошёл длинным путём.
		log.Printf("авторежим: номера шлюзов не прочитать (%v) — решаю по DNS", err)
	}

	dns := a.Dns
	if a.TunnelPodnyat != nil && a.TunnelPodnyat() {
		dnsAdres, lokalnyIP, uznali, prichina := a.adresFizicheskogoAdaptera()
		if !uznali {
			// Задвижке не предлагаем НИЧЕГО, даже Neizvestno: слепой заход —
			// это отсутствие наблюдения, а не наблюдение «не знаю». Предложи
			// мы Neizvestno — три слепых захода подряд (шесть минут по
			// страховочному тикеру) сдвинули бы обстановку, окно показало бы
			// человеку «неизвестно» вместо честного «вне дома», а из этой
			// ямы авторежим уже не выбрался бы: туннель-то поднят, следующий
			// заход тоже слепой.
			//
			// Слепота при этом не молчит вечно (см. PrichinaSlepoty): счётчик
			// подряд идущих слепых заходов растёт, и после PodryadDoPrichiny
			// причина становится видна человеку — до тех пор автоматический
			// режим только выглядит работающим, а на деле ничего не решает.
			log.Printf("авторежим: туннель поднят, а резолвер физического адаптера не узнать (%s) — заход слепой, туннель не трогаю", prichina)
			a.otmetitSlepotu(prichina)
			return Nablyudeniye{EstSet: true, ZondSlep: true}, false, a.Zadvizhka.Tekushcheye()
		}
		// Адрес физического адаптера известен — DnsZond спрашивает ЕГО
		// напрямую (DnsZond.AdresResolvera), в обход туннеля: заход больше
		// не слепой, ZondSlep не ставится. Приватность адреса тут больше не
		// условие (см. adresFizicheskogoAdaptera) — публичный резолвер
		// честно ответит «не дома», если это не наш роутер.
		a.sbrositSlepotu()
		// Кого именно выбрали в обход туннеля — в журнал: без этой строки
		// нельзя отличить «спросили домашний роутер и он честно подменил»
		// от «спросили кого попало» и от «запрос всё равно ушёл в туннель».
		log.Printf("авторежим: туннель поднят, спрашиваю резолвер физического адаптера %s с адреса %s", dnsAdres, lokalnyIP)
		tvorec := a.DnsPryamoy
		if tvorec == nil {
			tvorec = novyyDnsZondPryamoy
		}
		dns = tvorec(dnsAdres, lokalnyIP)
	} else {
		a.sbrositSlepotu()
	}

	// Подзонды идут один за другим на ОБЩЕМ ctx, и это намеренно: внешний
	// дедлайн остаётся жёстким потолком всего захода. Соблазн выдать
	// каждому подзонду свежий бюджет через context.WithoutCancel(ctx)
	// проверен и отвергнут 28.08: он лечит каскад, но заодно снимает
	// единственный предохранитель — зависший зонд после этого висит вечно,
	// и кнопка «Подключиться» не поднимает защиту НИКОГДА (стенд
	// TestPodklyuchitTaimautVsyoRavnoPodnimaetZashchitu в internal/sluzhba
	// виснет ровно на этом). Неизвестность обязана упираться в дедлайн и
	// трактоваться как «не дома» — это дороже лишнего VPN дома.
	//
	// Каскад лечится не здесь, а РАЗМЕРОМ бюджета у вызывающей стороны:
	// внешний таймаут обязан вмещать СУММУ номиналов подзондов
	// (Dns.Taimaut + Trafik.Taimaut, в бою 3с+4с). Тогда как бы честно
	// медленно ни ответил DNS в пределах своего номинала, прямому зонду
	// остаётся не меньше его собственного номинала, и вердикт не
	// переворачивается от одной лишь задержки DNS (жалоба 28.08: при нажатии
	// «Подключиться» дом не определялся). Сторож этого условия —
	// TestKnopkaVmeshchaetSummuNominalovZondov в internal/sluzhba.
	dnsStart := time.Now()
	dnsDoma, err := dns.DomaPoDns(ctx)
	dnsZanyalo := time.Since(dnsStart)
	dnsMolchit := false
	if err != nil {
		// Ошибка зонда — это ОТСУТСТВИЕ измерения, а не измерение «не дома»
		// (DnsZond.DomaPoDns возвращает её ровно тогда, когда не ответил ни
		// один контрольный домен). Раньше здесь стоял dnsDoma = false с
		// пометкой «безопасный дефолт», и различие, которое зонд честно
		// проводил, выбрасывалось прямо на этой строке: Reshit по
		// !DnsPriznakDoma отдавал VneDoma, задвижка при доверенном заходе
		// пропускала его с одного раза — и один немой заход поднимал туннель
		// посреди дома (авария 28.08, см. Nablyudeniye.DnsMolchit).
		dnsDoma = false
		dnsMolchit = true
	}
	// Строка нужна на живой машине хозяина: без неё «трафик не прошёл»
	// неотличимо от «мы сами обрезали ему бюджет DNS-подэтапом» — замер
	// следователя 28.08 поймал ровно это (DNS честно ответил за 280мс
	// вместо 50мс, тот же самый честный трафик получил другой вердикт
	// только из-за каскада бюджета, не из-за сети).
	if dedlayn, est := ctx.Deadline(); est {
		log.Printf("авторежим: DNS-подэтап занял %dмс, прямому зонду от общего бюджета захода осталось %s (если это меньше его номинала — вердикт «не дома» наш, а не сети)", dnsZanyalo.Milliseconds(), time.Until(dedlayn).Round(time.Millisecond))
	} else {
		log.Printf("авторежим: DNS-подэтап занял %dмс (общий бюджет захода не ограничен)", dnsZanyalo.Milliseconds())
	}
	// КОГО спросили и ЧТО ответили — в журнал.
	//
	// Разбор 09.09 упёрся ровно в это: у человека вне дома авторежим через
	// две секунды после подъёма туннеля объявил «дома» и погасил защиту, а
	// весь заход оставлял в журнале одну строку — сколько миллисекунд занял
	// DNS-подэтап. Ни адреса резолвера, ни ответов доменов, ни признака
	// того, что спрашивали своё же ядро, там не было, и причину пришлось
	// доказывать по косвенным уликам.
	if o, umeet := dns.(interface{ Otchet() OtchetZonda }); umeet {
		otchet := o.Otchet()
		log.Printf("авторежим: спрашивал %s%s — ответили %d из %d, подмен %d, контрольный домен %s [%s]",
			otchet.Rezolver, cherez(otchet.Cherez), otchet.Otvetili, len(otchet.Otvety),
			otchet.Podmen, otchet.Kontrolnyy, strings.Join(otchet.Otvety, " "))
	}

	// Память признака (перенос HomeSign.stands/rememberHomeSign с телефона,
	// см. PriznakPamyat): резолвер молчащим этот заход не считаем
	// (dnsMolchit трогать нельзя — см. Reshit и авария 28.08), а вот
	// честный ответ БЕЗ подмены признак не отменяет мгновенно, пока не
	// истёк PamyatPriznaka с последнего раза, когда его видели, — свежий
	// Wi-Fi мигает, и без памяти это выглядело бы как «дом моргает».
	// priznakDoma (а не сырой dnsDoma) идёт и в проверку трафика ниже, и в
	// Nablyudeniye — так же, как на телефоне трафик спрашивается по dnsHome
	// (памяти), а не по сырому dnsNow.
	seychas := time.Now()
	priznakDoma := dnsDoma
	if !dnsMolchit {
		if dnsDoma {
			a.Priznak.Zapomnit(seychas)
		} else if a.Priznak.Stoit(seychas, a.PamyatPriznakaD) {
			priznakDoma = true
			pamyat := PamyatPriznaka
			if a.PamyatPriznakaD > 0 {
				pamyat = a.PamyatPriznakaD
			}
			log.Printf("авторежим: DNS сейчас подмены не нашёл, но признак дома видели меньше %s назад — держим его до проверки трафиком", pamyat)
		}
	}

	var trafik *bool
	if priznakDoma {
		// PryamoyZond в TUN-режиме всё равно ходит наружу ЧЕРЕЗ туннель и
		// потому почти всегда «проходит» — это ложноположительный ВТОРОЙ
		// признак, а не первый. Опасности в этом нет: dnsDoma здесь уже
		// посчитан ПРЯМЫМ запросом к резолверу физического адаптера (или
		// системным вне туннеля, тоже честным), а Reshit при
		// !DnsPriznakDoma в любом случае вернёт VneDoma независимо от
		// TrafikPryamoy — трафик только подтверждает уже доказанное DNS,
		// самостоятельно защиту не снимет.
		if izmereno, proshel := a.Trafik.Proshel(ctx); izmereno {
			trafik = &proshel
			if !proshel {
				// Опровергнуто делом — держаться за память больше не на
				// чем (forgetHomeSign на телефоне при carried == false).
				a.Priznak.Zabyt()
			}
		}
	}

	// ЗАЧЕМ ЗДЕСЬ НЕТ ПРАВИЛА «подмена от публичного резолвера — это перехват».
	//
	// Оно напрашивается: замер 09.09 показал, что при поднятом туннеле запрос
	// к 8.8.8.8 возвращает 198.18.0.4, то есть подмену нашего же ядра. Но
	// ровно так же выглядит и настоящий ДОМ, когда роутер раздаёт публичный
	// резолвер и сам перехватывает DNS, — случай 25.08, ради которого
	// приватность адреса и перестала быть блокером. Различить эти два случая
	// по одному ответу нельзя, и запрет ломает возвращение домой (гейт поймал
	// это тестом TestZahodVTunneleSPublichnymAdresomOprashivayetsyaPryamoIDohoditDoDoma).
	//
	// Настоящее лекарство другое и стоит выше: пока туннель поднят (в том
	// числе ПОКА ПОДНИМАЕТСЯ), зонд спрашивает резолвер физического адаптера,
	// привязавшись к его адресу, и Windows выпускает такой пакет мимо туннеля.
	// Проверено дампом на стенде 09.09: ответы приходят честные.
	n := Nablyudeniye{EstSet: true, DnsPriznakDoma: priznakDoma, DnsMolchit: dnsMolchit, TrafikPryamoy: trafik}
	izm := a.Zadvizhka.Predlozhit(Reshit(n), dovereno)
	return n, izm, a.Zadvizhka.Tekushcheye()
}

// cherez — приписка «с какого адреса спрашивали», если привязка была.
func cherez(lokalny string) string {
	if lokalny == "" {
		return ""
	}
	return " (с адреса " + lokalny + ")"
}

// adresFizicheskogoAdaptera — DNS-адрес и локальный IP физического
// адаптера, если удалось узнать (SetevoyAdres). SetevoyAdres == nil (не
// собран через Novyy) — тоже «не узнали», тот же безопасный слепой путь.
//
// Приватность адреса больше не блокирует: раньше публичный DNS-сервер на
// физическом адаптере (роутер, раздающий 1.1.1.1/8.8.8.8) приравнивался к
// «адрес неизвестен», и заход оставался слепым НАВСЕГДА — Reshit при
// ZondSlep всегда возвращает Neizvestno, колбэк службы (avtorezhimKolbek)
// на Neizvestno не делает ничего, значит вернувшийся домой человек с таким
// роутером видел бы поднятый туннель бесконечно. Ложного «дома» отсюда не
// возникает: вердикт всё равно выносит честный ответ РЕЗОЛВЕРА на домашнее
// имя (см. DnsZond, Reshit) — публичный резолвер просто скажет «нет такого
// имени». Слепым остаётся только случай, когда физический адаптер не
// нашёлся вовсе или адреса резолвера у него нет (uznali=false) — тогда
// prichina объясняет, почему (см. Avtorezhim.PrichinaSlepoty).
func (a *Avtorezhim) adresFizicheskogoAdaptera() (dnsAdres string, lokalnyIP string, uznali bool, prichina string) {
	if a.SetevoyAdres == nil {
		return "", "", false, prichinaAdapterNeNaiden
	}
	dnsAdres, lokalnyIP, err := a.SetevoyAdres()
	if err != nil || dnsAdres == "" {
		return "", "", false, prichinaAdapterNeNaiden
	}
	return dnsAdres, lokalnyIP, true, ""
}
