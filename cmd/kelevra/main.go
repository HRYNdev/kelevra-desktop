// Kelevra для компьютера: код доступа, кнопка «Подключить», ядро sing-box под капотом.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/HRYNdev/kelevra-desktop/internal/hranenie"
	"github.com/HRYNdev/kelevra-desktop/internal/kopiya"
	"github.com/HRYNdev/kelevra-desktop/internal/obnovlenie"
	"github.com/HRYNdev/kelevra-desktop/internal/podpiska"
	"github.com/HRYNdev/kelevra-desktop/internal/prava"
	"github.com/HRYNdev/kelevra-desktop/internal/proksi"
	"github.com/HRYNdev/kelevra-desktop/internal/sluzhba"
	"github.com/HRYNdev/kelevra-desktop/internal/tunnel"
	"github.com/HRYNdev/kelevra-desktop/internal/vinsluzhba"
	"github.com/HRYNdev/kelevra-desktop/internal/yadro"
)

// argSluzhba/argTiho — режимы запуска этого же .exe (см. шапку файла).
// argSmena — не режим, а сообщение от прошлой копии: значение после флага —
// её pid (смена после обновления, zapustitSmenuPosleObnovleniya; перезапуск
// значка). argPriStarte — сообщение старых версий (запрос прав всего
// приложения при старте, до 0.6.77); новые его не шлют, разбор оставлен,
// чтобы такая смена не открыла лишнего окна (pokazatLiOkno).
const (
	argSluzhba   = "--sluzhba"
	argTiho      = "--tiho"
	argSmena     = "--smena"
	argPriStarte = "--pri-starte"
	// Установка службы Windows: единственное действие, ради которого
	// приложение просит администратора (первый запуск, «Дать права», после
	// обновления со старой версии без службы).
	argPostavitSluzhbu = "--postavit-sluzhbu"
	// Значок в трее без окна. Нужен вместе со службой Windows: она держит
	// туннель, но показать значок из неё нельзя — у службы нет сеанса, в
	// котором есть панель задач. Поэтому значок живёт отдельным лёгким
	// процессом в сеансе человека, и автозапуск ставит именно его.
	argTrey = "--trey"
)

// srokOzhidaniyaSmeny — сколько новая, уже повышенная копия ждёт смерти
// старой перед тем, как всё равно занять её место. Гонка 25.08 (при смене
// режима на секунды открывалось два окна) была устроена ровно наоборот —
// фиксированным time.Sleep(300ms) на СТОРОНЕ СТАРОЙ копии без всякой
// обратной связи; здесь ждёт та копия, что реально должна знать правду,
// и явным опросом, а не наугад.
const srokOzhidaniyaSmeny = 10 * time.Second

// srokPodnyatiyaSluzhby — сколько окно ждёт, пока отдельно запущенная служба
// отметится меткой копии. Дольше держать человека перед пустым экраном
// бессмысленно: если за 20 секунд служба не встала, дело не в медленном
// диске, а в реальном отказе (см. umeret ниже).
const srokPodnyatiyaSluzhby = 20 * time.Second

// srokUstanovkiSluzhby — сколько ждать копию с правами, которая ставит службу
// Windows (--postavit-sluzhbu): создание общей папки, права на неё (icacls),
// перенос данных, регистрация и запуск службы. Окно согласия Windows в этот
// срок не входит — ShellExecuteExW возвращается уже после ответа человека.
const srokUstanovkiSluzhby = 2 * time.Minute

// poprositUstanovkuSluzhby — просьба прав и установка службы Windows с
// ожиданием итога. Точка подмены для тестов: настоящий UAC в них не показать.
var poprositUstanovkuSluzhby = func(okno uintptr) error {
	return prava.PoprositIZhdat(okno, argPostavitSluzhbu, srokUstanovkiSluzhby)
}

func main() {
	papka := hranenie.Papka()
	putZhurnala, zakryt := otkrytZhurnal(papka)
	defer zakryt()

	// Окно и служба — теперь РАЗНЫЕ процессы одного .exe (беда 20.08: окно и
	// служба жили в одном процессе, и крестик на окне гасил ядро с прокси
	// молча). Системный прокси с 0.6.77 не ставит никто; уборку прокси старых
	// версий (proksi.UbratSled) из lovitPaniku зовёт только служба.
	// Исключение — snyatOsirotevshiySled ниже: это не «окно гасит прокси
	// живой службы», а уборка за старой версией, которая уже доказанно мертва
	// (без этого исключения жёсткая смерть процесса, которую не ловит ни
	// один сигнал, оставляла бы прокси висеть навсегда — см. её комментарий).
	//
	// KELEVRA_BEZ_OKNA=1 — синоним --sluzhba: на нём стоит мой стенд
	// (stend/windows.sh) и разбор беды у человека, менять эту переменную нельзя.
	// нельзя.

	// --panel <ссылка>: только окно панели своей сети (кнопка «Панель сети», okno_paneli.go).
	if ssylka, ok := ssylkaPaneliIzArgov(os.Args[1:]); ok {
		pokazatOknoPaneli(ssylka)
		return
	}

	// --trey: только значок в трее, без окна и без своего ядра. Так стартует
	// автозапуск, когда туннель держит служба Windows.
	if estArg(argTrey) {
		zhitZnachkom(papka, putZhurnala)
		return
	}

	// --derzhat-zapret: держатель запрета мимо туннеля, пока обновлённая служба
	// не поставит свой (zapret.go). Ни окна, ни ядра, ни трея.
	if estArg(argDerzhatZapret) {
		derzhatZapret(papka)
		return
	}

	// --snyat-zapret: аварийный выход руками — снять запрет мимо туннеля
	// (zapret.go). От администратора.
	if estArg(argSnyatZapret) {
		snyatZapretAvariyno(papka)
		return
	}

	// --postavit-sluzhbu: эта копия поднята через UAC ровно ради одного дела —
	// завести общую папку, перенести данные и зарегистрировать службу. Сделала
	// и ушла; ни окна, ни ядра, ни трея тут не бывает.
	if estArg(argPostavitSluzhbu) {
		postavitSluzhbuIUyti(putZhurnala)
		return
	}

	rezhimSluzhby := os.Getenv("KELEVRA_BEZ_OKNA") == "1" || estArg(argSluzhba)
	defer lovitPaniku(putZhurnala, rezhimSluzhby)
	log.Printf("--- запуск Kelevra %s (%s/%s), данные: %s", podpiska.Versiya, runtime.GOOS, runtime.GOARCH, papka)

	// Осиротевший след туннеля разбираем НА СТАРТЕ ЛЮБОЙ копии — до служебной
	// ветки ниже, до окна и задолго до первого подключения.
	//
	// Замер 31.08 на стенде: подняли туннель, сняли питание. После загрузки
	// адаптера нет, маршруты чистые — а tunnel.json остался лежать и
	// СЛЕДУЮЩИМ запуском убран не был, просто перезаписался новым pid при
	// следующем подключении. Причина ровно в этом месте: уборка стояла ниже
	// ветки rezhimSluzhby, то есть в процессе ОКНА, а туннель поднимает и след
	// пишет процесс СЛУЖБЫ (--sluzhba / KELEVRA_BEZ_OKNA=1, им же живёт стенд
	// и им же приложение висит в трее). Служба до уборки не доходила никогда.
	//
	// Уборка идемпотентна и от двойного вызова не портится: окно приберёт
	// след, поднятая им следом служба не найдёт уже ничего и промолчит.
	// Живая чужая копия защищена внутри — её след не трогаем (см. tunnel.UbratOsirotevshiy).
	snyatOsirotevshiySledTunnelya(papka)

	// Нас запустил диспетчер служб Windows — это отдельный режим, и узнаётся
	// он у системы, а не по аргументу: аргумент подставляет она сама, но при
	// ручном запуске с тем же аргументом службы вокруг нас нет, и svc.Run
	// повис бы, не дождавшись диспетчера.
	//
	// Стоит ВЫШЕ обычной служебной ветки и сразу после уборки следа туннеля:
	// уборка нужна и здесь (после жёсткого выключения компьютера служба
	// поднимется первой и до окна), а вот всё оконное ниже — уже нет.
	if vinsluzhba.PodSluzhboy() {
		log.Printf("запущены " + vinsluzhba.Dispetcherom)
		if err := vinsluzhba.Krutit(func(ctx context.Context) {
			rabotaSluzhbyWindows(ctx, papka, putZhurnala)
		}); err != nil {
			log.Printf("служба "+vinsluzhba.Sistema+" не встала: %v", err)
		}
		return
	}

	if rezhimSluzhby {
		zapustitSluzhbu(papka, putZhurnala)
		return
	}

	// Системный прокси, оставленный СТАРОЙ версией (прокси-режим до 0.6.77):
	// жёсткая смерть её процесса или обновление из прокси-режима оставляют
	// запись в реестре человека висеть без ядра за ней, и у человека НЕ
	// грузится ни один сайт. Новые версии прокси не ставят; убрать чужой
	// след — наше дело (snyatOsirotevshiySled).
	snyatOsirotevshiySled(papka)
	// То же самое для туннеля (вывод у проверки другой: там снимать нечего,
	// там надо УБЕДИТЬСЯ, что после жёсткой смерти ничего не осталось) стоит
	// ВЫШЕ, до ветки служебного режима — см. snyatOsirotevshiySledTunnelya и
	// комментарий у самого вызова.

	// Свежесть больше не подменяет .exe САМА на холодном старте (заказ 26.08:
	// обновление приходит само, а ставит его человек нажатием, а не автомат —
	// раньше здесь стоял obnovitsya(), который качал и ставил новую сборку
	// молча, без единого клика, и человек это «автоматом» не видел никогда:
	// копия успевала стать свежей раньше, чем он моргал). Находка и предложение
	// — теперь дело службы сразу после подъёма (internal/sluzhba.
	// SleditZaObnovleniem: первая проверка не ждёт периода), установка —
	// только по тычку человека в пузырь трея (PostavitNaydennoe). Здесь
	// остаётся только уборка ХВОСТА прошлого обновления.
	ubratHvostProshlogoObnovleniya()

	// --smena <pid> — эта копия поднята сменой (после обновления): старая
	// копия (тот самый pid) ещё может быть жива и держит метку. adresKopii
	// ждёт её смерти сама, а не идёт по обычной
	// ветке «нашёл чужую живую копию» (см. её комментарий).
	smenaPID, _ := argSmenaPID()

	tiho := tihiyZapusk(os.Args)
	priStarte := priStarteZapusk(os.Args)

	// Службы Windows нет — сперва просим права на её установку (решение
	// владельца 17.10: «скачал, дал права админа, ВСЁ, РАБОТАЕТ»). Неполного
	// режима без прав больше нет, и открыть окно без службы значит открыть его
	// на «Не подключено». Просим ДО adresKopii: иначе уже открытое окно
	// мигнуло бы поверх запроса прав, а своё служебное без прав поднялось бы
	// впустую. Отказ — окно откроется на «Для работы Kelevra нужны права
	// администратора» с кнопкой «Дать права».
	//
	// estChuzhayaKopiya считаем, только когда остальные условия уже пройдены:
	// kopiya.Nayti при мёртвой метке ждёт ответа до kopiya.Skolko, и платить
	// эту цену на КАЖДОМ обычном запуске незачем.
	sluzhbaEst, errSluzhby := vinsluzhba.Ustanovlena()
	estChuzhayaKopiya := false
	if !sluzhbaEst && errSluzhby == nil && !tiho && smenaPID == 0 {
		_, estChuzhayaKopiya = kopiya.Nayti(papka)
	}
	if nuzhnoStavitSluzhbuNaStarte(runtime.GOOS, sluzhbaEst, errSluzhby, tiho, smenaPID, estChuzhayaKopiya) {
		if postavitSluzhbuNaStarte() {
			// Общая папка только что заведена — с этой секунды данные и метка
			// службы живут там (hranenie.Papka смотрит туда сама).
			papka = hranenie.Papka()
			zapustitZnachok()
		}
	}
	// Запись автозапуска — на копию в Program Files, если она там есть
	// (pochinka_avtozapuska.go). После установки службы выше копия там уже
	// лежит; окно из «Загрузок» тоже пишет путь Program Files, не свой.
	pochinitAvtozapusk()

	// Окно — ВНЕ замка (см. adresKopii): pokazatOkno не возвращается, пока
	// человек не закроет окно.
	adres, chuzhaya, itogOkna := adresKopii(papka, putZhurnala, smenaPID, false)
	// Место занято живой копией СТАРЕЕ нас — просим её уйти и занимаем сами.
	//
	// Иначе человек, запустивший новый файл руками, остаётся со старой
	// версией и уверенностью, что обновился (замер 08.09, разбор — в шапке
	// mesto_novoy_kopii.go). Обычное обновление уходит само, но запуск
	// установщика руками этого пути не знает.
	if chuzhaya && smenaPID == 0 && zanyatMestoEsliMyNovee(adres) {
		adres, chuzhaya, itogOkna = adresKopii(papka, putZhurnala, smenaPID, true)
	}
	if smenaPID > 0 {
		// Второй заход уборки — и он-то и убирает хвост по-настоящему. Первый
		// (ubratHvostProshlogoObnovleniya выше по main) звучит ещё ДО zhdatSmenu,
		// когда старая копия жива и держит свой файл: Windows не даёт удалить
		// запущенный .exe, os.Remove тихо отказывает, и <имя>.old остаётся
		// лежать на виду рядом с приложением до следующего запуска руками —
		// ровно то, что человек и видел 02.09 («появляется .old, и всё»).
		// Здесь старая копия уже подтверждённо мертва (zhdatSmenu внутри
		// adresKopii), файл свободен, откатываться больше некуда и незачем:
		// новая версия работает.
		ubratHvostPosleSmeny()
	}
	// Обновление (--tiho --smena, см. zapustitSmenuPosleObnovleniya) со старой
	// версии, у которой службы не было (прокси-режим): та же просьба прав, что
	// при первом запуске. Служебное этой копии, увидев службу, уступит ей
	// место само (peredatMestoSluzhbeWindows). Разбор — sluzhba_pri_obnovlenii.go.
	if smenaPID > 0 && tiho && !priStarte {
		postavitSluzhbuPosleObnovleniya()
		rasskazatChtoObnovilis(adres)
	}
	// pokazatLiOkno, а не голое !tiho: смена после обновления приходит с --tiho
	// (obnovlenie.go: zapustitSmenuPosleObnovleniya), и до 02.09 этого хватало,
	// чтобы человек, нажавший «Обновить» в открытом окне, остался вовсе без
	// окна — вся жалоба 02.09 целиком (разбор в шапке smena_okna.go).
	if pokazatLiOkno(tiho, smenaPID, priStarte, itogOkna) {
		// Беда 23.08: adresKopii уже отличает «нашёл чужую копию» от «поднял
		// свою службу», но раньше main звал pokazatOkno одинаково в обоих
		// случаях — второе окно создавалось поверх уже открытого первого, оба
		// опрашивали /api/sostoyanie независимо, и второе слало podklyuchit
		// на уже работающее ядро (та самая ошибка Zapustit, см. yadro.go).
		// Если копия чужая, сперва пробуем поднять уже существующее окно —
		// и только если его не нашли (не успело появиться), откатываемся на
		// старое поведение и создаём своё.
		if chuzhaya {
			log.Printf("адрес взят у чужой копии, пробую поднять её окно вместо создания своего")
			// Человек кликнул значок в трее — живая копия могла висеть там
			// неделями, и её собственная периодическая проверка
			// (internal/sluzhba.SleditZaObnovleniem) ещё нескоро дойдёт до
			// своего тика. Открытие окна — момент не хуже холодного старта,
			// чтобы спросить: толкаем чужую копию проверить, но не ждём её
			// ответа — это не наше дело здесь и не имеет права задержать
			// открытие окна.
			podtolknutFonovuyuProverku(adres)
			if podnyatChuzheeOkno() {
				return
			}
			log.Printf("чужое окно не нашлось, открываю своё")
		}
		// Переезд службы на другой порт окно переживает САМО, не закрываясь:
		// сторож переводит его на новый адрес (storozh_okna.go). Открывать
		// второе окно в этом же процессе нельзя — go-webview2 падает внутри
		// себя, проверено на живом стенде 09.09.
		//
		// Значок трея — при открытии (фоном, окно не ждёт) и при закрытии:
		// крестик окна в трей не сворачивает, и без живого --trey приложение
		// пропадало с глаз совсем (ноут 01-3, 24.10; znachok_odin.go).
		go podnyatZnachokEsliNet("открытии окна")
		pokazatOkno(adres)
		podnyatZnachokEsliNet("закрытии окна")
	}
}

// adresKopii отвечает на единственный вопрос запуска: по какому адресу живёт
// ядро — уже поднятое кем-то или поднятое нами прямо сейчас. Не возвращается,
// пока ответа нет: если своя служба не встала, зовёт umeret. Второе
// возвращаемое значение — адрес взят у ЧУЖОЙ копии (kopiya.Nayti), а не
// поднят нами только что: вызывающему это нужно, чтобы решить, пробовать ли
// поднять чужое уже открытое окно вместо создания своего (см. main()).
// Третье — что смена застала на экране (itogSmenyOkna): было ли у прошлой
// копии открытое окно и ушло ли оно. По нему main решает, вернуть ли человеку
// окно взамен закрытого (pokazatLiOkno). Вне смены оно нулевое: закрывать было
// нечего, а значит и возвращать нечего.
//
// Всё решение целиком — под замком ОС. Беда 23.08: Диспетчер задач показывал
// по несколько Kelevra.exe сразу («(3)» и «(9)»), и отключение с двумя
// открытыми окнами падало ошибкой. Nayti() читает файл-метку, а служба
// записывает её не мгновенно: между стартом первой службы и появлением метки
// есть окно длиной в подъём службы. Два .exe, запущенных подряд, оба проходят
// Nayti() с ответом «копии нет» и оба поднимают своё ядро на одни порты —
// stend/dvoynoy_zapusk.sh ловил это 5 раз из 5, с замком 0 из 5. Файл не
// умеет быть атомарным сам с собой между двумя процессами, замок ОС умеет.
//
// Замок живёт ровно в этой функции, и это главное в её существовании: окно
// показывает уже вызывающий, снаружи. Держи мы замок до конца процесса —
// починка гонки стоила бы штатного сценария «щёлкнул по значку, пока
// приложение работает»: второй .exe висел бы на чужом замке все 20 секунд,
// ещё не дойдя до чтения метки, и человек видел бы, что ничего не
// происходит. Под wine это не проверить (окна нет), поэтому запрет держится
// не стендом, а формой: pokazatOkno вызвать отсюда попросту нельзя.
//
// posleUstupki — прежняя копия только что уступила нам место
// (zanyatMestoEsliMyNovee); если это была служба Windows, её поднимает
// диспетчер, а не мы (vybratPodyomYadra).
func adresKopii(papka, putZhurnala string, smenaPID int, posleUstupki bool) (string, bool, itogSmenyOkna) {
	// Срок ожидания тот же, что окно и так готово ждать службу: дольше держать
	// человека всё равно нечем. Не взяли (истёк срок или примитив недоступен) —
	// идём по старой схеме: это прежнее поведение, а не новый отказ.
	zamok, estZamok := kopiya.Vzyat(srokPodnyatiyaSluzhby)
	if !estZamok {
		log.Printf("замок запуска не взят за %s (держит другой запуск или примитив недоступен), продолжаю без него", srokPodnyatiyaSluzhby)
	}
	defer zamok.Otdat()

	var itogOkna itogSmenyOkna
	if smenaPID > 0 {
		// Смена (после обновления): старая копия жива и держит
		// метку нарочно. Ждём её смерти вместо того, чтобы, как обычная
		// вторая копия, открыть её (умирающее) окно.
		zhdatSmenu(smenaPID)
		// МЕТКУ СТИРАЕМ, ТОЛЬКО ЕСЛИ ОНА ОТ ТОЙ САМОЙ УМЕРШЕЙ КОПИИ.
		//
		// Разбор с живой машины 09.09, обновление 0.6.62 → 0.6.63. В 23:20:54
		// диспетчер поднял службу новой версии, она записала свою метку и
		// начала работать. Секундой позже стартовала эта ветка, стёрла метку
		// как «оставшуюся от умирающей», и стала ждать, когда служба поставит
		// новую. Служба второй раз её не ставит — ей незачем. Через двадцать
		// секунд копия решала, что службы нет, и поднимала свою: на машине
		// оказывалось два хозяина одного туннеля. Каждый следующий запуск
		// приложения добавлял ещё одного — у человека их стало три, они
		// дрались за сетевой адаптер и за файл кеша ядра, ядро падало, а окна
		// показывали каждое своё состояние.
		if _, pid, est := kopiya.KtoZanyal(papka); est && pid != smenaPID {
			log.Printf("место уже занял другой процесс (pid %d, а сменяем %d) — метку не трогаю", pid, smenaPID)
		} else {
			kopiya.Osvobodit(papka)
		}
		// Окно старой копии — ОТДЕЛЬНЫЙ процесс (не smenaPID, это pid
		// службы): о смерти своей службы оно узнаёт только от собственного
		// сторожа (storozh_okna.go), а тот терпит 3 промаха по 2с (≈6с) —
		// нарочно медленно, чтобы не закрыть окно на разовую заминку живой
		// службы. Не закрой мы его сами прямо сейчас — на эти секунды на
		// экране будет два окна разом: мёртвое старое (ещё не дождалось
		// своего сторожа) и новое, которое вот-вот откроет эта копия. Старая
		// служба уже подтверждённо мертва (zhdatSmenu выше), поэтому её окно
		// закрыть безопасно прямо сейчас, не дожидаясь чужого таймаута.
		//
		// Итог этого закрытия — не побочная мелочь, а замер, по которому main
		// узнаёт, ждёт ли человек окна взамен: другого источника этой правды
		// у новой копии нет (см. шапку smena_okna.go).
		itogOkna = zakrytStaroeOkno()
	} else if adres, est := kopiya.Nayti(papka); est {
		// Приложение уже работает: открываем его окно, а не поднимаем второе
		// ядро на те же порты. Для человека двойной запуск выглядит как
		// «показать окно».
		log.Printf("копия уже запущена, открываю её окно: %s", adres)
		return adres, true, itogOkna
	}

	// Служба Windows установлена — значит ядро и туннель держит она, а не мы.
	// Своего служебного процесса тут быть не должно вовсе: два хозяина у одного
	// туннеля означают борьбу за адаптер и за порт, а метка запуска — вещь одна
	// на машину. Наше дело здесь скромное: убедиться, что служба поднята, и
	// дождаться её метки (решение и разбор 17.10 — vybratPodyomYadra).
	ustanovlena, errUst := vinsluzhba.Ustanovlena()
	if errUst != nil {
		log.Printf("не спросить "+vinsluzhba.Dispetcher+", стоит ли служба "+vinsluzhba.Sistema+": %v", errUst)
	}
	if podyom := vybratPodyomYadra(ustanovlena, errUst, posleUstupki); podyom.zhdatSluzhbuWindows {
		if posleUstupki {
			log.Printf("служба "+vinsluzhba.Sistema+" уступила место — жду, пока "+vinsluzhba.Dispetcher+" поднимет её новой версией (до %s)", podyom.srok)
		} else if rabotaet, err := vinsluzhba.Rabotaet(); err == nil && !rabotaet && podyom.zapuskat {
			log.Printf("служба " + vinsluzhba.Sistema + " установлена, но стоит — поднимаю")
			if err := vinsluzhba.Zapustit(); err != nil {
				log.Printf("не поднять службу "+vinsluzhba.Sistema+": %v", err)
			}
		}
		adres, err := zhdatMetkuSluzhbyDo(papka, podyom.srok)
		if err != nil {
			// Своё служебное рядом со службой Windows не поднимаем и тут: без
			// прав оно падает на закрытой папке данных (замер 17.10), с
			// правами — становится вторым хозяином туннеля, как только служба
			// вернётся. Молча уходить тоже нельзя: человек нажал на значок.
			umeret(putZhurnala, "служба Kelevra не поднялась", err)
		}
		log.Printf("работаю через службу "+vinsluzhba.Sistema+": %s", adres)
		if posleUstupki {
			// Диспетчер поднимает службу из ЕЁ файла. Запусти человек новую
			// версию из другой папки — служба вернётся прежней версией; молча
			// это не оставляем, по журналу должно быть видно почему.
			if v := versiyaSluzhby(adres); v != "" && obnovlenie.Sravnit(podpiska.Versiya, v) > 0 {
				log.Printf("ВНИМАНИЕ: служба "+vinsluzhba.Sistema+" вернулась версией %s, а мы %s — её файл лежит в другом месте и не обновлён", v, podpiska.Versiya)
			}
		}
		// После уступки окно открываем СВОЁ: окно прежней копии (если было)
		// принадлежит старой версии, поднимать его вместо своего незачем.
		return adres, !posleUstupki, itogOkna
	}
	// Службы ещё нет: поднимаем её ОТДЕЛЬНЫМ отсоединённым процессом и ждём
	// метку копии. Раньше это же место поднимало службу прямо тут, в процессе
	// окна, — и служба умирала вместе с окном.
	adres, err := podnyatSluzhbuOtdelno(papka)
	if err != nil {
		umeret(putZhurnala, "служба Kelevra не поднялась за 20 секунд", err)
	}
	return adres, false, itogOkna
}

// argSmenaPID ищет "--smena <pid>" среди аргументов запуска (см. константы
// вверху файла). Это не режим самого запуска, а сообщение от прошлой,
// ещё не повышенной копии, которая только что позвала ShellExecuteW.
func argSmenaPID() (int, bool) {
	for i, a := range os.Args {
		if a == argSmena && i+1 < len(os.Args) {
			if pid, err := strconv.Atoi(os.Args[i+1]); err == nil && pid > 0 {
				return pid, true
			}
		}
	}
	return 0, false
}

// zhdatSmenu ждёт смерть старой копии (её pid передан аргументом --smena),
// прежде чем эта, уже повышенная копия займёт её место. Замена гонки
// (фиксированный time.Sleep(300ms) на стороне СТАРОЙ копии, без всякой
// обратной связи от новой) явным опросом:
// новая копия — та, что реально должна знать правду о смерти старой, а не
// наоборот. Не дождалась за srokOzhidaniyaSmeny — не виснем вечно, старая
// копия и правда могла зависнуть, но след в журнале обязателен: молчать о
// таком нельзя.
func zhdatSmenu(pid int) {
	predel := time.Now().Add(srokOzhidaniyaSmeny)
	for zhivProcess(pid) {
		if time.Now().After(predel) {
			log.Printf("смена режима: старая копия (pid %d) не завершилась за %s, занимаю её место всё равно", pid, srokOzhidaniyaSmeny)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Printf("смена режима: старая копия (pid %d) завершилась, занимаю её место", pid)
}

// snyatOsirotevshiySled убирает системный прокси, оставленный СТАРОЙ версией
// Kelevra (прокси-режим до 0.6.77). Новые версии прокси не ставят никогда;
// запись остаётся у тех, кто обновился из прокси-режима или у кого старая
// версия умерла жёстко (Диспетчер задач, выключение, пропадание питания —
// жалоба 20.08: после этого не грузится ни один сайт).
//
// Две проверки, и снимаем, только если прошли обе:
//  1. живой старой копии рядом нет. Живая копия старой версии свой прокси
//     держит сама и снимет его сама, когда уступит место (ustupit_mesto);
//     трогать его из окна при живом ядре — дыра 20.08. Живая копия этой или
//     более новой версии прокси не держит — ей не мешаем.
//  2. в реестре стоит НАШ адрес (из метки старой версии или 127.0.0.1:2412) —
//     это проверяет сама proksi.UbratSled. Чужой прокси не трогаем никогда.
func snyatOsirotevshiySled(papka string) {
	if adres, zhiva := kopiya.Nayti(papka); zhiva && !kopiyaBezProksi(adres) {
		return
	}
	proksi.UbratSled()
}

// versiyaBezProksi — первая версия, которая системный прокси не ставит.
const versiyaBezProksi = "0.6.77"

// kopiyaBezProksi — живая копия по этому адресу той версии, что прокси уже не
// ставит (versiyaBezProksi или новее). Не ответила о версии — считаем старой: её
// прокси не трогаем.
func kopiyaBezProksi(adres string) bool {
	v := versiyaChuzhoyKopii(adres)
	return v != "" && obnovlenie.Sravnit(v, versiyaBezProksi) >= 0
}

// snyatOsirotevshiySledTunnelya — та же беда, что чинит snyatOsirotevshiySled
// выше, но вопрос другой и ответ другой. Зовётся РАНЬШЕ него: не в окне, а на
// старте любой копии, включая служебную (см. вызов в main и его комментарий —
// именно на этом стенд 31.08 и поймал невыполненную уборку).
//
// У системного прокси авария 31.08 состояла в том, что запись ОСТАЛАСЬ и её
// надо СНЯТЬ. У туннеля снимать нечего и, по разбору ядра, оставаться нечему
// (см. шапку internal/tunnel): адаптер wintun принадлежит процессу ядра и
// уничтожается драйвером вместе с ним, а маршруты auto_route прописаны на
// LUID этого адаптера — нет адаптера, нет и маршрутов.
//
// Но разбор — это чтение чужого кода, а не замер, и молчаливое доверие
// собственному разбору уже стоило человеку интернета один раз за сутки.
// Поэтому проверяем приборно: след на диске говорит, что прошлая копия
// поднимала туннель и ушла НЕ штатно (штатный выход след снимает сам), а
// net.Interfaces() отвечает, жив ли ещё адаптер с этим именем.
//
// Адаптер жив — разбор неверен, и об этом надо сказать вслух в журнал, а не
// молчать: журнал уезжает разработчику суточной отправкой (internal/zhurnaly),
// и это единственный способ узнать правду с машины человека. Сам след
// снимается в обоих случаях: он описывает намерение прошлой копии, а не
// состояние системы, и хранить его дальше значит копить ложную тревогу.
func snyatOsirotevshiySledTunnelya(papka string) { uborkaSledaTunnelya(papka, nil) }

// uborkaSledaTunnelya — то же самое, но с подменяемой проверкой адаптера:
// случай «адаптер пережил процесс» иначе не проверить вовсе, а он тут самый
// важный. nil — боевая проверка (tunnel.Zhivoy, чтение net.Interfaces()).
// sledTunnelyaPriStarte — какой адаптер держала прошлая копия, если её след
// нашёлся на старте. Пусто, если следа не было.
//
// Зачем в пакетной переменной. Уборка следа стоит в самом начале main, ДО
// службы и до всего остального (см. её комментарий — иначе служба Windows до
// неё не доходит вовсе). Значит к моменту, когда служба спрашивает «держал ли
// кто-то туннель до меня», следа на диске уже нет: его сняла эта же уборка.
// Замер на стенде 11.09.2026: связь после обновления со старой версии не
// поднималась именно поэтому — проверка читала файл, стёртый минутой раньше
// в том же процессе.
var sledTunnelyaPriStarte string

func uborkaSledaTunnelya(papka string, zhiv tunnel.Adapter) {
	// С 11.09.2026 живой адаптер при мёртвой копии — ЧАСТЫЙ И ШТАТНЫЙ случай,
	// а не признак аварии: обновление больше не гасит ядро, оно переживает
	// смену версии, и туннель всё это время работает (см. yadro/peredacha.go).
	// Спрашиваем об этом раньше всего: и след трогать нельзя (он описывает
	// живую связь, а не остаток мёртвой), и пугать журнал человека незачем.
	// Записка лежит рядом с конфигом ядра, то есть на уровень глубже папки
	// приложения: путь берём у hranenie, а не достраиваем от papka руками.
	if p, zhivo := yadro.ZhivoPoZapiske(hranenie.PapkaYadra()); zhivo {
		log.Printf("ядро прошлой копии живо (pid %d, адаптер %q) — туннель не прерывался, "+
			"след не трогаю: его примет эта копия", p.PID, p.Adapter)
		return
	}
	_, zhiva := kopiya.Nayti(papka)
	itog := tunnel.UbratOsirotevshiy(zhiva, zhiv)
	if !itog.BylSled {
		return
	}
	// Запоминаем ДО всех выходов ниже: след снят, и другого способа узнать,
	// что прошлая копия держала туннель, у службы уже не будет.
	sledTunnelyaPriStarte = itog.Adapter
	if itog.AdapterVisit {
		log.Printf("ВНИМАНИЕ: прошлый запуск умер жёстко, а сетевой адаптер туннеля %q ЖИВ — "+
			"разбор ядра обещал, что адаптер уходит вместе с процессом; проверьте маршрутизацию", itog.Adapter)
		return
	}
	log.Printf("прошлый запуск умер жёстко в туннельном режиме; адаптер %q не пережил процесс, "+
		"маршрутизация чистая — убрал только след на диске", itog.Adapter)
}

// ubratHvostProshlogoObnovleniya убирает <имя>.old, оставшийся от прошлого
// тычка в пузырь (obnovlenie.Postavit переименовывает старый файл, а не
// удаляет — пока он был запущен, удалить было нельзя). Раньше эту же строку
// звал obnovitsya() на каждом холодном старте попутно со своей автоматической
// подменой .exe (см. её комментарий в main()); теперь это единственное, что
// здесь осталось от того пути — тихо, без сети и не блокируя запуск.
func ubratHvostProshlogoObnovleniya() {
	put, err := obnovlenie.PutSebya()
	if err != nil {
		log.Printf("уборка хвоста обновления: не знаю, где лежу: %v", err)
		return
	}
	obnovlenie.UbratHvost(put)
}

// ubratHvostPosleSmeny — та же уборка, но в единственной точке, где хвост
// ОБЯЗАН убраться: новая копия только что дождалась подтверждённой смерти
// старой (zhdatSmenu), и файл, который держала та копия, свободен.
//
// Здесь уборка не «попутная тишина», как на холодном старте, а исполнение
// обещания человеку: жалоба 02.09 начинается с того, что рядом с приложением
// остаётся лежать <имя>.old. Поэтому и повторы (освобождение файла на Windows
// отстаёт от смерти процесса), и разговор вслух при неудаче: молча оставить
// хвост на виду — значит повторить ту самую жалобу и не оставить следа, по
// которому её потом разбирать.
func ubratHvostPosleSmeny() {
	put, err := obnovlenie.PutSebya()
	if err != nil {
		log.Printf("уборка хвоста после смены: не знаю, где лежу: %v", err)
		return
	}
	if !obnovlenie.HvostEst(put) {
		// Смена ради ПРАВ (--smena после UAC), а не ради обновления: файл никто
		// не подменял, убирать нечего. Молчим — строка «убрал» там, где ничего
		// не было, соврала бы в журнале, который потом и разбирают.
		return
	}
	if obnovlenie.UbratHvostSPovtorami(put) {
		log.Printf("уборка хвоста после смены: прошлая сборка убрана, рядом с приложением чисто")
		return
	}
	log.Printf("ВНИМАНИЕ: хвост прошлого обновления рядом с %s убрать не вышло — он останется на виду у человека "+
		"до следующего запуска (уберёт ubratHvostProshlogoObnovleniya)", put)
}

// estArg — есть ли такой флаг среди os.Args.
func estArg(arg string) bool {
	for _, a := range os.Args[1:] {
		if a == arg {
			return true
		}
	}
	return false
}

// nuzhnoStavitSluzhbuNaStarte решает, просить ли на этом старте права на
// установку службы Windows. Чистая функция — решение проверяется тестом без
// настоящего UAC:
//
//	os                — службы Windows есть только в Windows.
//	sluzhbaEst/oshibka — служба уже стоит, или диспетчер служб не ответил
//	                     (не зная положения, лезть ставить хуже, чем не
//	                     делать ничего: окно покажет «Дать права»).
//	tiho              — автообновление (--tiho --smena) или автозапуск с
//	                     Windows (--tiho): не человек только что открыл окно.
//	                     После обновления служба ставится своим путём
//	                     (postavitSluzhbuPosleObnovleniya).
//	smenaPID          — эта копия уже И ЕСТЬ смена (после обновления).
//	estChuzhayaKopiya — рядом уже висит живая копия: человек кликнул значок
//	                     в трее у неё. Её окно само покажет «Дать права».
//
// Отметки «уже спрашивали» тут нет нарочно: без прав приложение не работает
// вовсе, и каждый новый запуск руками — та же просьба, что и первый.
func nuzhnoStavitSluzhbuNaStarte(os string, sluzhbaEst bool, oshibka error, tiho bool, smenaPID int, estChuzhayaKopiya bool) bool {
	if (os != "windows" && os != "linux") || sluzhbaEst || oshibka != nil {
		return false
	}
	return !tiho && smenaPID == 0 && !estChuzhayaKopiya
}

// postavitSluzhbuNaStarte исполняет решение nuzhnoStavitSluzhbuNaStarte:
// просит права (окно UAC) и ждёт, пока копия с правами поставит службу.
// true — служба поставлена.
func postavitSluzhbuNaStarte() bool {
	log.Printf("служба " + vinsluzhba.Sistema + " не установлена — прошу права администратора на её установку")
	if err := poprositUstanovkuSluzhby(0); err != nil {
		log.Printf("служба "+vinsluzhba.Sistema+" при старте не поставлена (%v) — окно откроется с кнопкой «Дать права»", err)
		return false
	}
	log.Printf("служба " + vinsluzhba.Sistema + " поставлена при старте")
	return true
}

// zapustitZnachok поднимает значок в трее отдельным процессом (--trey): у
// службы Windows значка нет (нет сеанса), а без значка человек, закрыв окно,
// не видит, что приложение работает. При входе в систему значок поднимает
// автозапуск; сразу после установки службы — мы.
//
// Переменная — точка подмены для тестов: настоящий вызов порождает процесс.
var zapustitZnachok = func() {
	if put, err := zapustitSebyaZanovo(argTrey); err != nil {
		log.Printf("значок после установки службы не запущен (%s): %v", put, err)
	}
}

// podnyatSluzhbuOtdelno запускает службу отдельным процессом (zapusk_windows.go
// / zapusk_other.go) и ждёт, пока она отметится меткой копии — так же, как
// это видит следующий двойной щелчок пользователя.
func podnyatSluzhbuOtdelno(papka string) (string, error) {
	if err := zapustitOtdelnuyuSluzhbu(); err != nil {
		return "", err
	}
	predel := time.Now().Add(srokPodnyatiyaSluzhby)
	for time.Now().Before(predel) {
		if adres, est := kopiya.Nayti(papka); est {
			log.Printf("служба поднялась отдельным процессом: %s", adres)
			return adres, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "", fmt.Errorf("не дождался метки службы за %s", srokPodnyatiyaSluzhby)
}

// zhitZnachkom — режим --trey: только значок в панели задач, без окна и без
// своего ядра.
//
// Зачем отдельный процесс. Туннель держит служба Windows, но значок из неё не
// показать: у службы нет сеанса, в котором есть панель задач. Раньше значок
// жил в служебном процессе, и это работало ровно потому, что тот процесс был
// в сеансе человека — со службой такое кончилось.
//
// Чего этот режим НЕ делает, и это главное: он не гасит туннель при выходе.
// Выход из значка убирает значок, а не снимает защиту со всей семьи. Отключить
// туннель можно кнопкой в окне или пунктом «Отключить» в самом значке.
func zhitZnachkom(papka, putZhurnala string) {
	log.Printf("режим значка: туннель держит служба, значок держим мы")
	// --trey --smena <pid>: этот значок поднят прежним значком, который увидел
	// службу новее себя (perezapusk_treya.go). Ждём его ухода ДО своего
	// значка — иначе на секунду в трее два значка, — и убираем хвост: файл,
	// из которого жил прежний значок, теперь свободен. С повторами: смерть
	// процесса и освобождение его файла на Windows не одно мгновение.
	//
	// Холодный старт (автозапуск при входе) до этой правки хвоста не убирал
	// вовсе: ветка --trey уходит из main раньше ubratHvostProshlogoObnovleniya.
	smenaPID, posleSmeny := argSmenaPID()
	if posleSmeny {
		log.Printf("значок: перезапуск после обновления службы, жду ухода прежнего значка (pid %d)", smenaPID)
		zhdatSmenu(smenaPID)
	}
	// Один значок на сеанс (znachok_odin.go): замок держим всю жизнь
	// процесса. Занят — значок уже есть (его подняли автозапуск, окно или
	// установка службы почти одновременно с нами), второй не ставим.
	srokZamka := time.Duration(0)
	if posleSmeny {
		srokZamka = srokZamkaZnachkaPosleSmeny
	}
	if !mozhnoStavitZnachok(zanyatMestoZnachka(srokZamka), posleSmeny, oknoTreyaEst()) {
		log.Printf("значок: в этом сеансе значок уже есть (другой процесс) — второй не ставлю, выхожу")
		return
	}
	if posleSmeny {
		go ubratHvostPosleSmeny()
		// Linux: окна прошлой версии сторожа не имеют — заменить их окном новой.
		go zamenitOknaProshloyVersii()
	} else {
		go ubratHvostProshlogoObnovleniya()
	}
	// Запись автозапуска — на копию в Program Files (pochinka_avtozapuska.go):
	// значок и есть то, что автозапуск поднимает при входе.
	pochinitAvtozapusk()
	if ustanovlena, _ := vinsluzhba.Ustanovlena(); ustanovlena {
		if rabotaet, err := vinsluzhba.Rabotaet(); err == nil && !rabotaet {
			if err := vinsluzhba.Zapustit(); err != nil {
				log.Printf("не поднять службу "+vinsluzhba.Sistema+": %v", err)
			}
		}
	}
	// Значок живёт в сеансе человека — ему и убирать системный прокси старой
	// версии: служба Windows до ветки реестра человека не дотягивается, а
	// окно после обновления могут не открыть днями.
	snyatOsirotevshiySled(papka)
	// Адрес службы значку нужен, чтобы показывать состояние и открывать окно.
	// Не дождались — значок всё равно ставим: без него человек не поймёт, что
	// приложение вообще запущено, и полезет запускать второе.
	if adres, err := zhdatMetkuSluzhby(papka); err == nil {
		log.Printf("значок работает через службу: %s", adres)
	} else {
		log.Printf("значок без службы: %v", err)
	}

	vyhod := make(chan struct{}, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("трей: авария в потоке значка: %v\n%s", r, debug.Stack())
			}
		}()
		zapustitTrey(vyhod)
	}()

	// Слежка за версией службы (perezapusk_treya.go): служба строго новее —
	// значок перезапускается тем же .exe, на диске уже новым.
	stop := make(chan struct{})
	perezapusk := make(chan string, 1)
	go func() {
		adres := func() (string, bool) { return kopiya.Nayti(papka) }
		if v, nado := zhdatNovuyuSluzhbu(podpiska.Versiya, posleSmeny, shagSlezhkiTreya, adres, versiyaSluzhby, stop); nado {
			perezapusk <- v
		}
	}()
	// Подсказка значка по состоянию службы (opros_znachka.go): хука службы у
	// этого процесса нет, без опроса она вечно «отключено».
	go oprashivatSostoyanie(shagOprosaZnachka, func() (string, bool) { return kopiya.Nayti(papka) },
		sostoyanieSluzhby, pometitZashchitu, stop)
	// Напоминание об оплате пузырём (napominanie_oplaty.go).
	go oprashivatNapominaniya(pervyyZahodNapominaniya, shagNapominaniya,
		func() (string, bool) { return kopiya.Nayti(papka) },
		napominanieSluzhby, pokazatOblachkoOplaty, otmetitNapominanieSluzhby, stop)
	for {
		versiya, nado := zhdatSignalIliPerezapusk(vyhod, perezapusk)
		if !nado {
			break
		}
		// Сперва новая копия, потом уход: не запустилась — остаёмся жить
		// старым значком, человек без значка хуже, чем значок старой версии.
		// Новая сама ждёт нашей смерти (--smena) до своего значка.
		log.Printf("значок: служба уже версии %s, значок — %s; перезапускаю значок", versiya, podpiska.Versiya)
		put, err := zapustitSebyaZanovo(argTrey, argSmena, strconv.Itoa(os.Getpid()))
		if err != nil {
			log.Printf("значок: не запустил новый значок из %s: %v — остаюсь как есть", put, err)
			continue
		}
		log.Printf("значок: новый значок запущен из %s, снимаю свой и ухожу", put)
		close(stop)
		ubratZnachokPriZavershenii()
		return
	}
	close(stop)
	log.Printf("режим значка: выход. Туннель остаётся у службы, снимать его не наше дело")
}

// zhdatMetkuSluzhby ждёт, пока служба Windows объявит свой адрес.
//
// Отдельно от podnyatSluzhbuOtdelno, хотя ожидание то же: там мы САМИ подняли
// процесс и знаем, что он вот-вот отзовётся, а тут служба живёт своей жизнью и
// могла подниматься ещё до входа человека в систему. Разные причины ждать —
// разные сообщения об отказе, и по журналу видно, чего именно не дождались.
func zhdatMetkuSluzhby(papka string) (string, error) {
	return zhdatMetkuSluzhbyDo(papka, srokPodnyatiyaSluzhby)
}

// zhdatMetkuSluzhbyDo — то же ожидание со своим сроком: после уступки места
// служба возвращается через паузу диспетчера (vybratPodyomYadra).
func zhdatMetkuSluzhbyDo(papka string, srok time.Duration) (string, error) {
	predel := time.Now().Add(srok)
	for time.Now().Before(predel) {
		if adres, est := kopiya.Nayti(papka); est {
			return adres, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "", fmt.Errorf("служба "+vinsluzhba.Sistema+" не оставила метку за %s", srok)
}

// postavitSluzhbuIUyti — тело режима --postavit-sluzhbu.
//
// Отдельной функцией, а не строчкой в main: у неё своя ответственность и свой
// разговор с человеком. Отказ здесь не молчит — иначе человек нажал кнопку,
// увидел окно администратора, согласился, и ничего не произошло.
func postavitSluzhbuIUyti(putZhurnala string) {
	put, err := os.Executable()
	if err != nil {
		umeret(putZhurnala, "Не найден путь к файлу Kelevra", err)
	}
	log.Printf("ставлю службу "+vinsluzhba.Sistema+" из %s", put)
	if err := vinsluzhba.UstanovitPolnostyu(put); err != nil {
		log.Printf("служба не установилась: %v", err)
		skazat("Служба Kelevra не установлена",
			"Без службы Kelevra подключение невозможно."+
				"\n\n"+err.Error())
		os.Exit(1)
	}
	log.Printf("служба " + vinsluzhba.Sistema + " установлена и запущена")
}

// zapustitSluzhbu — режим --sluzhba (и его синоним KELEVRA_BEZ_OKNA=1):
// ядро, HTTP-служба и ожидание сигнала остановки, без окна и без проверки
// обновлений (её уже сделала копия, которая эту службу подняла).
//
// Это единственное место, где ставится системный прокси, поэтому и снимать
// его при выходе (штатном и аварийном) должно только оно — иначе процесс окна
// снимал бы прокси, который поставил не он, и делал бы это на закрытии
// крестиком, что и было исходной бедой.
func zapustitSluzhbu(papka, putZhurnala string) {
	// Обычный служебный процесс: живёт в сеансе человека, показывает значок
	// в трее и сам снимает системный прокси за собой.
	rabotaSluzhby(context.Background(), papka, putZhurnala, true)
}

// rabotaSluzhbyWindows — то же самое, но под диспетчером служб Windows.
//
// Отличий ровно два, и оба вынужденные. Значка в трее нет: у службы нет
// интерактивного сеанса, показывать его некому и негде. Системный прокси не
// снимается: он лежит в ветке реестра ПОЛЬЗОВАТЕЛЯ, а служба работает под
// системной учётной записью и попала бы в чужой профиль — ставит и снимает
// его оконная часть, она же и убирает осиротевший след.
func rabotaSluzhbyWindows(ctx context.Context, papka, putZhurnala string) {
	// Служба от системы должна запускать файл, куда обычный пользователь не
	// пишет (Program Files). Установленная прежними версиями смотрит на exe
	// в Загрузках или профиле: при старте с правами системы копируем себя в
	// Program Files, перерегистрируем службу и уходим с отказом, диспетчер
	// поднимает её уже оттуда. Не вышло — работаем как работали, повтор на
	// следующем старте.
	if perenesena, err := vinsluzhba.PerenestiVProgramFiles(); err != nil {
		log.Printf("служба "+vinsluzhba.Sistema+": не перенесла себя в Program Files (%v) — работаю с прежнего места", err)
	} else if perenesena {
		log.Printf("служба " + vinsluzhba.Sistema + ": перерегистрирована на копию в Program Files, ухожу с отказом — " + vinsluzhba.Dispetcher + " поднимет её оттуда")
		os.Exit(1)
	}
	// Тихая установка ставит обновление из службы, и новая версия поднимается
	// тоже службой — эта ветка уходит из main() раньше холодной уборки
	// (ubratHvostProshlogoObnovleniya), и прошлая сборка лежала рядом с
	// приложением в <имя>.old до перезагрузки (ПК 17.10: 0.6.73 в Загрузках
	// после обновления на 0.6.74). Прежний процесс к этому моменту уже ушёл
	// (диспетчер поднимает службу после его выхода), но файл Windows
	// отпускает не мгновенно — отсюда уборка с повторами и в стороне, чтобы
	// не держать подъём службы.
	go ubratHvostPosleSmeny()
	rabotaSluzhby(ctx, papka, putZhurnala, false)
}

// rabotaSluzhby — общее тело обоих режимов. vneshniy отменяется, когда работу
// пора сворачивать: у службы Windows это команда диспетчера, у обычного
// процесса он бессрочный, и остановку приносит сигнал или «Выход» из трея.
func rabotaSluzhby(vneshniy context.Context, papka, putZhurnala string, sTreem bool) {
	s, err := sluzhba.Novaya()
	if err != nil {
		umeret(putZhurnala, "Kelevra не смогла подготовить свои файлы", err)
	}
	// Штатный уход — отметка для испытания пульта: перезапуск после него не
	// падение. os.Exit (обновление, авария) отметки не оставляет.
	defer s.PultVyhod()
	// Хук подключается тут, а не живёт внутри internal/sluzhba: пакет sluzhba
	// про трей и Windows ничего не знает (см. комментарий поля). На Windows
	// это настоящий пузырь (trey_windows.go), на остальных платформах — след
	// в журнале для стенда (trey_other.go); обе реализации лежат в одном
	// пакете main, поэтому здесь имя одно и то же независимо от ОС.
	s.OblachkoObnovleniya = pokazatOblachkoObnovleniya
	s.MetkaObnovleniya = pometitObnovlenie
	// Значок говорит, поднята ли связь — см. cmd/kelevra/metka_zashchity.go.
	s.MetkaZashchity = pometitZashchitu
	// Кнопка «Дать права» (ручка /api/dat_prava, если окно позвало её, а не
	// свою привязку kelevraDatPrava): просит права и ставит службу.
	s.PostavitSluzhbuWindows = func() error {
		return poprositUstanovkuSluzhby(0)
	}
	s.SluzhbaWindowsEst = func() bool {
		est, _ := vinsluzhba.Ustanovlena()
		return est
	}
	// Служба Windows работает от системы: автозапуск человека — дело окна.
	s.AvtozapuskVOkne = !sTreem
	if sTreem {
		s.PerezapuskPosleObnovleniya = zapustitSmenuPosleObnovleniya
	} else {
		// Служба Windows перезапускает себя не сама. Новую копию порождать
		// нельзя вовсе: она стартует обычным процессом, диспетчер служб про
		// неё ничего не знает, и на машине оказываются два хозяина одного
		// туннеля. Вместо этого служба завершается с отказом, а поднимает её
		// заново диспетчер — самоподъём прописан при установке (vinsluzhba).
		s.PerezapuskPosleObnovleniya = perezapustitSluzhbuPosleObnovleniya
		// И уходит она с отказом, а не с нулём: диспетчер служб поднимает
		// заново только то, что упало. Нулевой выход он считает штатной
		// остановкой и оставляет службу лежать до перезагрузки.
		s.ZadatVyhod(func() {
			log.Printf("служба " + vinsluzhba.Sistema + ": ухожу после обновления, " + vinsluzhba.Dispetcher + " поднимет новую версию")
			os.Exit(1)
		})
	}
	// Тычок в пузырь трея зовёт этот же метод напрямую (trey_windows.go:
	// tychokVPuzyr) — пакет trey про internal/sluzhba ничего не знает, тем же
	// принципом, что и OblachkoObnovleniya выше.
	ustanovitObnovlenie = s.PostavitNaydennoe
	slushatel, url, err := s.Slushat()
	if err != nil {
		umeret(putZhurnala, "Локальный порт занят или заблокирован", err)
	}
	server := &http.Server{Handler: s.Obsluzhit()}
	go func() {
		if err := server.Serve(slushatel); err != nil && err != http.ErrServerClosed {
			log.Printf("служба остановилась: %v", err)
		}
	}()
	if err := kopiya.Zanyat(papka, url, time.Now()); err != nil {
		log.Printf("не смог отметить запуск (второй запуск не будет пойман): %v", err)
	}
	defer kopiya.Osvobodit(papka)

	ctx, otmena := context.WithCancel(vneshniy)
	defer otmena()

	// Ядро прошлой копии, если оно живо, принимаем ПЕРВЫМ делом — до
	// авторежима и до любого решения о подключении. Причина простая: если
	// связь уже работает, решать нечего, её надо взять, а не поднимать
	// заново. Именно так обновление перестаёт рвать туннель (11.09.2026,
	// см. internal/sluzhba/priyom_yadra.go и yadro/peredacha.go).
	//
	// Синхронно, а не в горутине: авторежим ниже спрашивает у ядра его
	// состояние, и запусти мы приём параллельно, он успел бы увидеть
	// «ничего не поднято» и поднять второе ядро рядом с живым.
	s.PrinyatZhivoeYadro(ctx, sledTunnelyaPriStarte)
	// Сторож ядра: работавшее ядро упало или зависло — поднять снова, под
	// запретом и с отсечкой частоты, независимо от авторежима
	// (internal/sluzhba/storozh_yadra.go). Сразу после приёма: принятое ядро
	// тоже под его присмотром.
	go s.StorozhYadra(ctx)
	// Пульс X-Sostoyanie — до первого запроса к выдаче (подключение и
	// профиль ниже уходят сразу): иначе первый /info едет без пульса, а
	// следующий запрос бывает через час (internal/sluzhba PervyyPuls).
	s.PervyyPuls()
	if !sTreem {
		// Служба Windows только что поставлена по просьбе человека — связь
		// поднимается сама (флаг кладёт установщик, см. hranenie).
		go s.PodklyuchitPosleUstanovki(ctx)
	}
	// Служебное в сеансе человека уступает место службе Windows, как только
	// та поставлена и работает («Дать права», установка после обновления).
	vyhodIzTreya := make(chan struct{}, 1)
	if sTreem {
		go peredatMestoSluzhbeWindows(ctx, s, url, vyhodIzTreya)
	}

	go s.ObnovlyatProfil(ctx)
	// Своя сеть: переход по очереди узлов профиля (пакет ochered). У профиля с одним узлом — молчит.
	go s.VestiOcheredUzlov(ctx)
	// Копия, которую человек не закрывал днями, никогда больше не проходит
	// obnovitsya() (он звучит один раз при холодном старте, выше по main()) —
	// без этой строки 0.6.23 и 0.6.24 не долетели бы до него никогда, сколько
	// бы дней приложение ни висело в трее. Только СПРАШИВАЕТ и запоминает
	// находку для /api/sostoyanie — не ставит сама (см. комментарий метода).
	go s.SleditZaObnovleniem(ctx, periodFonovoyProverki())
	// Ядро тоже сверяется со свежей подписанной сборкой и меняется при
	// следующем подключении (internal/sluzhba/smena_yadra.go).
	go s.SveryatYadro(ctx, periodFonovoyProverki())
	// Перезапуск ядра, который нужен, но не срочно (новый профиль, новое
	// ядро), — при смене сети, пробуждении, в тихое окно или по сроку
	// (internal/sluzhba/otlozhennyy_perezapusk.go).
	go s.VestiOtlozhennyyPerezapusk(ctx)
	// Сеть есть (доказано мимо ядра), а туннель мёртв — перезапуск ядра по
	// лестнице 45 с / 2 / 5 / 15 мин (internal/sluzhba/samopodyom.go).
	go s.VestiSamopodyom(ctx)
	// Раз в сутки, в конце дня, копия отдаёт свои журналы разработчику
	// (internal/zhurnaly). Тот же ctx, что у двух горутин выше — defer
	// otmena() гасит всех троих разом. Тумблер человека проверяется внутри,
	// на каждом тике: выключил — следующий же тик промолчит.
	go s.SleditZaZhurnalami(ctx, sluzhba.ShagSlezhkiZaZhurnalami)
	// Записи с полями из журнала ядра: тем же ctx, что и остальная слежка.
	go s.SleditZaYadrom(ctx, sluzhba.ShagChteniyaYadra)
	// Сон машины: после пробуждения фоновые дела ждут готовую сеть, а отказы
	// «сеть недоступна» до неё не в счёт (internal/sluzhba/gotovnost_seti.go).
	go s.SleditZaSnom(ctx)
	// Раз в минуту копия спрашивает у ядра его счётчики и копит СВОЙ расход:
	// сервер считает трафик по ключу доступа, а под ключом ходит ещё и
	// телефон — сколько прогнал именно этот компьютер, знает только он сам.
	go s.SchitatTrafik(ctx, sluzhba.ShagUchetaTrafika)
	// Раз в полчаса копия спрашивает сервер, не поменялись ли списки правил.
	// До 09.09 этого не спрашивал никто: обновление кеша звалось ровно один
	// раз — сразу после удачного подъёма связи. У того, чья машина работает
	// сутками, правила не менялись никогда, и это была честная жалоба.
	go s.SveryatPravila(ctx, sluzhba.ShagSverkiPravil)
	// Пульт мозга (internal/pult): испытание новых настроек и пульс
	// X-Sostoyanie, лёгкий опрос /info при opros.info_min и долгий опрос при
	// kanal.dolgiy_opros. Без пульта последние два молчат.
	go s.SleditZaPultom(ctx)
	go s.SleditZaSvodkoy(ctx)
	go s.SleditZaDolgimOprosom(ctx)
	// Вход домой: открытый ключ устройства мозгу (пока не принят) и проба
	// связи с домом, пока ядро работает с эндпоинтом «Дом».
	go s.SleditZaDomom(ctx, sluzhba.ShagSlezhkiZaDomom)

	// Авторежим по умолчанию выключен (см. hranenie.Nastroyki.Avtorezhim) —
	// заводим служителя, только если человек сам его включил в прошлый раз.
	// Останавливать отдельно не нужно: служитель слушает тот же ctx, что
	// ObnovlyatProfil выше, и defer otmena() гасит обоих разом.
	if s.Nastroyki.Avtorezhim {
		s.ZapustitAvtorezhim(ctx)
	}
	// Без авторежима (ручной режим, автомат выключен пультом) связь на
	// старте поднимает автоподключение — если человек был подключён до
	// перезагрузки (internal/sluzhba/avtopodklyuch.go).
	go s.PodklyuchitPriStarte(ctx)

	log.Printf("служба слушает %s", url)
	fmt.Println("KELEVRA-SLUZHBA", url)

	// Значок в трее — обязательное завершение переделки из b924080: без
	// него служба живёт невидимкой (закрыл окно — защита работает, но
	// понять это и выключить нечем). Своя горутина со своим recover: отказ
	// трея (включая Windows без explorer.exe, как на моём стенде под wine)
	// не имеет права уронить службу с прокси.
	if sTreem {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("трей: авария в потоке значка, продолжаю без него: %v\n%s", r, debug.Stack())
				}
			}()
			zapustitTrey(vyhodIzTreya)
		}()
		// Напоминание об оплате пузырём (napominanie_oplaty.go): значок в этом же процессе.
		go oprashivatNapominaniya(pervyyZahodNapominaniya, shagNapominaniya,
			func() (string, bool) { return url, true },
			napominanieSluzhby, pokazatOblachkoOplaty, otmetitNapominanieSluzhby, nil)

		zhdatSignal(vyhodIzTreya)
	} else {
		// Служба Windows: остановку приносит диспетчер служб отменой контекста.
		// Сигналы сюда не доходят вовсе, а значка в трее нет по устройству:
		// интерактивного сеанса у службы не бывает.
		<-vneshniy.Done()
		log.Printf("служба " + vinsluzhba.Sistema + ": " + vinsluzhba.Dispetcher + " попросил остановиться")
	}

	// Место чтения журнала ядра — синхронно, пока процесс точно жив: горутина
	// слежки по отмене контекста могла не успеть до выхода.
	s.ZapomnitMestoChteniyaYadra()

	// Значок обязан исчезнуть ДО того, как гаснет ядро: путь «Выход» из
	// меню трея снимает его сам (trey_windows.go), но этот путь —
	// остановка службы Windows, обновление, диспетчер задач — до сих пор
	// проходил мимо, и человек видел «Kelevra: ...работает» над мёртвой
	// защитой (см. ubratZnachokPriZavershenii в trey_windows.go/other.go).
	ubratZnachokPriZavershenii()

	// Не голый Ostanovit: перезапуск, шедший в эту секунду (самоизлечение
	// «Дома», сторож), поднял бы ядро уже после ухода службы — сирота с
	// туннелем без хозяина. Здесь ядро больше не запускается вовсе, идущий
	// переход обрывается и дожидается (internal/sluzhba/perehody.go).
	s.OstanovitYadroPriVyhode()
	if sTreem {
		// Системный прокси старой версии (прокси-режим до 0.6.77), если он
		// ещё висит: уборка в сеансе человека. Чужой прокси не трогается.
		proksi.UbratSled()
		// В службе Windows этой строки нет намеренно: системный прокси лежит
		// в ветке реестра ПОЛЬЗОВАТЕЛЯ, и убирать его из-под системной учётной
		// записи значит промахнуться мимо профиля человека.
	}
	// След туннеля — той же природы: ядро ушло, адаптер вместе с ним, и
	// следующий запуск не должен искать то, чего мы сами штатно убрали.
	tunnel.UbratMetku()
}

// zhdatSignal держит служебный режим живым до Ctrl+C, остановки извне или
// «Выход» из значка в трее (vyhodIzTreya) — оба пути должны довести дело до
// одного и того же штатного завершения ниже (Ostanovit + Snyat), а не
// выйти через os.Exit из чужого потока.
func zhdatSignal(vyhodIzTreya <-chan struct{}) {
	zhdatSignalIliPerezapusk(vyhodIzTreya, nil)
}

// zhdatSignalIliPerezapusk — то же ожидание, плюс третий исход для значка:
// служба стала новее, пора перезапуститься (perezapusk_treya.go). true и
// версия службы — перезапуск; false — сигнал или «Выход». perezapusk nil —
// третьего исхода нет (из nil-канала select не читает никогда).
func zhdatSignalIliPerezapusk(vyhodIzTreya <-chan struct{}, perezapusk <-chan string) (string, bool) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	select {
	case <-stop:
		log.Printf("служебный режим: получен сигнал, останавливаюсь")
	case <-vyhodIzTreya:
		log.Printf("служебный режим: «Выход» из трея, останавливаюсь")
	case v := <-perezapusk:
		return v, true
	}
	return "", false
}

// umeret — единственный выход из строя, который видит пользователь.
// Просто упасть приложение не имеет права: у оконной сборки нет консоли,
// и «ничего не произошло» — это всё, что человек увидел бы вместо причины.
func umeret(putZhurnala, chto string, err error) {
	log.Printf("ОТКАЗ: %s: %v", chto, err)
	tekst := chto + ".\n\n" + err.Error()
	if putZhurnala != "" {
		tekst += "\n\nПодробности записаны в файл:\n" + putZhurnala
	}
	skazat("Kelevra не запустилась", tekst)
	os.Exit(1)
}

// lovitPaniku превращает аварию в текст на экране и строку в журнале.
// Ловится только авария главной горутины — этого хватает для старта,
// где и случается почти всё, что может пойти не так у пользователя.
//
// snyatProksi — этот процесс сейчас служба (единственная, кто ставит системный
// прокси)? Процесс окна прокси не ставил и снимать чужой не должен: иначе
// авария окна (или само его закрытие) гасила бы защиту, которую поднял
// отдельный процесс службы, — та же дыра, которую разводит вся эта переделка.
func lovitPaniku(putZhurnala string, snyatProksi bool) {
	r := recover()
	if r == nil {
		return
	}
	log.Printf("АВАРИЯ: %v\n%s", r, debug.Stack())
	tekst := fmt.Sprintf("Kelevra аварийно остановилась.\n\n%v", r)
	if putZhurnala != "" {
		tekst += "\n\nПодробности записаны в файл:\n" + putZhurnala
	}
	skazat("Kelevra остановилась", tekst)
	if snyatProksi {
		// os.Exit минует код после lovitPaniku в main (там же снимается
		// прокси), а авария ядра оставляет системный прокси включённым точно
		// так же, как обычное закрытие окна — снимаем его и на этом пути.
		proksi.UbratSled()
		// Метку туннеля НЕ снимаем: этот путь заканчивается os.Exit(2), то
		// есть ядро остаётся жить сиротой ровно до тех пор, пока его не
		// прибьёт ОС. Снятый след соврал бы следующему запуску, что туннеля
		// не было; оставленный заставит его ПРОВЕРИТЬ адаптер приборно
		// (snyatOsirotevshiySledTunnelya) — а это ровно то, что тут нужно.
	}
	os.Exit(2)
}

// tihiyZapusk отвечает на единственный вопрос запуска: показывать ли окно.
// Вынесено из main отдельной функцией не ради красоты — это место я ломал
// дважды за три дня, каждый раз чиня прошлую поломку:
//
//	25.08 (7f31c1c): жалоба на два открытых окна — при смене режима на
//	      секунды показывались два окна разом. Закрыл её тем, что новая копия
//	      стала молчать ВСЕГДА: `tiho := estArg(argTiho) || estSmena`.
//	27.08: жалоба, что окно не работает до перезапуска, — то самое
//	      «всегда» съело и окно после смены ПРАВ, ради которой человек и жал
//	      кнопку. Лечение прошлой болезни стало новой болезнью.
//
// Различие между двумя случаями лежало в коде всё это время, ровно в одном
// флаге: автообновление шлёт `--tiho --smena <pid>` (obnovlenie.go:
// zapustitSmenuPosleObnovleniya), а смена прав после UAC — только
// `--smena <pid>` (internal/prava: Poprosit). --smena сообщает ПРИЧИНУ
// перезапуска, а нужно ли окно — несёт свой собственный флаг --tiho, и
// подменять один другим нельзя.
//
// Сама по себе это одна строка; ценность в том, что её теперь держит тест
// (main_test.go) на всех четырёх наборах аргументов, какие приложение реально
// себе шлёт. Третьего раза в этом месте быть не должно.
func tihiyZapusk(args []string) bool {
	for _, a := range args {
		if a == argTiho {
			return true
		}
	}
	return false
}

// priStarteZapusk — тот же разбор, что и tihiyZapusk, но для argPriStarte:
// эта копия поднята запросом прав всего приложения при старте — так делали
// версии до 0.6.77 (см. комментарий у константы).
func priStarteZapusk(args []string) bool {
	for _, a := range args {
		if a == argPriStarte {
			return true
		}
	}
	return false
}
