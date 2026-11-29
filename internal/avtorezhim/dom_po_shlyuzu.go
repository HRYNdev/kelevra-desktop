package avtorezhim

import (
	"errors"
	"fmt"
	"strings"
)

// slovaSvoegoAdaptera — куски описания/имени, по которым отсеивается НАШ
// собственный TUN-адаптер (или чужой VPN): профиль не всегда даёт нам
// заранее знать точное системное имя интерфейса (internal/konfig задаёт
// interface_name динамически), поэтому фильтр — по типу и по подстроке в
// описании, как и обычные VPN-клиенты друг у друга.
//
// Лежит здесь, а не рядом с чтением адаптера: список нужен и Windows-пути
// (SetevoyAdapter, шлюз), и стендовому (шлюз из /proc/net/route), а два
// одинаковых списка на две платформы разъедутся в первый же день.
var slovaSvoegoAdaptera = []string{"wireguard", "wintun", "sing-box", "tun"}

// DomashnieShlyuzyPoUmolchaniyu — аппаратные номера домашних шлюзов, зашитые
// в сборку.
//
// Пока список один: мост роутера Cudy WR3000E, 192.168.1.1 (замер 09.09.2026
// прямо с роутера — `ip link show br-lan`). Он же виден клиентам, подключённым
// через оба репитера: те работают мостом и своих адресов не раздают, поэтому
// шлюз на всю квартиру один и номер у него один.
//
// Почему списком, а не одним значением: смена роутера, вторая квартира и
// проводной сегмент с другим шлюзом — обычные вещи, и каждая из них не повод
// выпускать новую версию. Список переопределяется полем
// [Avtorezhim.DomashnieShlyuzy].
var DomashnieShlyuzyPoUmolchaniyu = []string{
	"80:af:ca:82:17:91",
}

// EtoDomashniyShlyuz — совпадает ли номер шлюза с одним из домашних.
//
// Сравнение нестрогое к виду записи: Windows отдаёт «80-AF-CA-82-17-91»,
// роутер пишет «80:af:ca:82:17:91», человек может вписать «80af.ca82.1791».
// Различать эти три записи значило бы ловить опечатку вместо сети.
func EtoDomashniyShlyuz(mak string, domashnie []string) bool {
	nash := golyyMak(mak)
	if nash == "" {
		return false
	}
	for _, d := range domashnie {
		if golyyMak(d) == nash {
			return true
		}
	}
	return false
}

// EstDomashniyShlyuz — есть ли домашний хоть среди одного из прочитанных
// шлюзов.
//
// Вопрос ставится именно так, а не «какой шлюз главный». Маршрутов по
// умолчанию на машине бывает несколько (Radmin VPN, Hamachi, ZeroTier,
// корпоративный клиент), и который из них окажется первым или лучшим по
// метрике — их дело, не наше. Нам нужно знать одно: виден ли рядом домашний
// роутер. Если виден — человек дома, чем бы ни был занят остальной список.
//
// Замер, из которого это правило родилось, — в MakiShlyuzov: 09.09.2026
// человек сидел дома, Wi-Fi отдавал домашний шлюз, а вердикт вынес Radmin
// VPN, стоявший в списке первым.
func EstDomashniyShlyuz(maki []string, domashnie []string) bool {
	for _, m := range maki {
		if EtoDomashniyShlyuz(m, domashnie) {
			return true
		}
	}
	return false
}

// golyyMak — только шестнадцатеричные цифры, нижним регистром: разделители
// у разных источников разные, а значение одно.
func golyyMak(mak string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(mak) {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) != 12 {
		return "" // не MAC: пустая строка, мусор, обрезок
	}
	return s
}

// domashnieShlyuzy — список, по которому идёт сравнение в этом заходе.
func (a *Avtorezhim) domashnieShlyuzy() []string {
	if len(a.DomashnieShlyuzy) > 0 {
		return a.DomashnieShlyuzy
	}
	return DomashnieShlyuzyPoUmolchaniyu
}

// makiShlyuzov — номера шлюзов физической сети.
//
// Пустое поле значит «читать шлюзы некому», а НЕ «взять боевое чтение»: так
// же устроены TunnelPodnyat и SetevoyAdres. Боевое чтение ставит только
// [Novyy] — иначе каждый тест, собирающий Avtorezhim литералом, молча ушёл
// бы на настоящие шлюзы машины, где его гоняют, и проверял бы не своё
// правило, а сеть сборщика (так и вышло на Windows-раннере 09.09).
func (a *Avtorezhim) makiShlyuzov() ([]string, error) {
	if a.MakiShlyuzovFunc == nil {
		return nil, errShlyuzNeChitaetsya
	}
	return a.MakiShlyuzovFunc()
}

// errShlyuzNeChitaetsya — «читать шлюз некому». Отдельная ошибка, чтобы её
// было видно в журнале как настройку, а не как сбой сети.
var errShlyuzNeChitaetsya = errors.New("чтение шлюза не подключено")

// errSosedBezAdresa — строка соседа в таблице есть, а аппаратный номер в ней
// нулевой: Windows ещё разрешает адрес (после сна, после смены сети).
var errSosedBezAdresa = errors.New("адрес соседа ещё не разрешён (нули)")

// nulevoyMak — номер из одних нулей: «записи ещё нет», а не номер шлюза.
func nulevoyMak(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// NeVseShlyuzy — номера части шлюзов прочитаны, части нет. Возвращается
// ВМЕСТЕ с прочитанными номерами.
//
// Зачем. ПК 01-6 (журналы 18.10–28.11.2026): сразу после сна или старта
// домашний Wi-Fi ещё без соседа в ARP, а виртуальный адаптер (Radmin VPN,
// 02:00:00:00:51:00) уже отвечает. Прежде читался только он — «не домашний»,
// туннель вверх, через 1–3 с роутер виден — «дома», туннель вниз, а
// следующий старт ядра падал на занятом адаптере. Пока не прочитаны все
// шлюзы, «не дома» по номерам не выносится (см. Avtorezhim.Zahod).
type NeVseShlyuzy struct {
	Bedy []string
}

func (e *NeVseShlyuzy) Error() string {
	return "не все шлюзы опознаны: " + strings.Join(e.Bedy, "; ")
}

// itogChteniya — общий итог чтения шлюзов для обеих платформ: ни одного —
// ошибка без номеров; часть — номера и *NeVseShlyuzy; все — номера.
func itogChteniya(maki, bedy []string) ([]string, error) {
	if len(maki) == 0 {
		return nil, fmt.Errorf("ни один шлюз не опознан: %s", strings.Join(bedy, "; "))
	}
	if len(bedy) > 0 {
		return maki, &NeVseShlyuzy{Bedy: bedy}
	}
	return maki, nil
}

// VerdiktPoShlyuzam — решён ли вопрос «дома ли» прочитанными номерами.
// Домашний среди прочитанных — дома, сколько бы шлюзов ни молчало. Не
// найден, но часть шлюзов не прочитана (nepolno) — не решён: молчащий может
// оказаться домашним роутером, которому после сна ещё не ответил ARP.
func VerdiktPoShlyuzam(maki []string, nepolno bool, domashnie []string) (reshen, doma bool) {
	if EstDomashniyShlyuz(maki, domashnie) {
		return true, true
	}
	return !nepolno, false
}
