# sing-box-win — план

Трей-приложение для Windows (windigo) со встроенным ядром sing-box-lx (как Go-библиотека, без отдельного sing-box.exe).

## Принятые решения

| Вопрос | Решение |
|---|---|
| Конфигурация | Полные sing-box JSON-профили + импорт ссылок (`vless://`, `ssh://`, WireGuard/AmneziaWG `.conf`) с генерацией профиля по шаблону |
| Права для TUN | GUI работает без прав; при старте профиля с `tun` приложение перезапускает себя с повышением прав через UAC (`ShellExecuteEx` с verb `runas`) |
| Дополнительно | route rules + remote `rule_set` (.srs); окно логов |
| Сборка | `replace github.com/sagernet/sing-box => ../sing-box-lx` + сабмодули; кросс-компиляция с Linux, только windows/amd64 |

## Поддерживаемые типы (собственный реестр, а не `include.*`)

- **Inbounds:** `tun`, `mixed`, `direct`
- **Endpoints:** `wireguard` (+ AmneziaWG 1.x/2.0/3.x, тег `with_awg`)
- **Outbounds:** `direct`, `block`, `vless` (TLS/REALITY/utls, транспорты ws/grpc/http/httpupgrade + `xhttp`, тег `with_xhttp`), `ssh`
- **DNS-транспорты:** `local`, `udp`, `tcp`, `tls`, `https`, `quic`, `h3`, `hosts`, `fakeip` (тег `with_quic`)
- **Сервисы / сертификаты:** не нужны (пустые реестры)
- Профиль с неподдерживаемым типом отклоняется при проверке с понятной ошибкой: `unknown outbound type: ...`

Build tags: `with_gvisor,with_wireguard,with_awg,with_utls,with_xhttp,badlinkname,tfogo_checklinkname0`
ldflags: `-checklinkname=0 -s -w -H windowsgui -X constant.Version=...`

## Структура

```
sing-box-win/
  go.mod                 module sing-box-win; replace на ../sing-box-lx и 4 сабмодуля
  main.go                single-instance mutex, разбор аргументов (--start <profile>, --elevated), RunAsMain
  core/
    registry.go          минимальные реестры inbound/outbound/endpoint/dns
    runner.go            Start/Stop/Check (box.New + ctx), статусы, перехват паник
    logsink.go           PlatformLogWriter → кольцевой буфер + подписчики
    inspect.go           профиль содержит tun? (для решения о повышении прав)
  profile/
    store.go             %APPDATA%\sing-box-win\profiles\*.json, settings.json (последний профиль, автозапуск)
    template.go          шаблон: tun|mixed inbound, dns, route + rule_set, final outbound
    importer/
      vless.go           vless:// → outbound (security=tls|reality, type=ws|grpc|httpupgrade|xhttp, fp, pbk, sid, sni, flow, encryption)
      ssh.go             ssh://user:pass@host:port → outbound
      wireguard.go       INI .conf → endpoint (Jc/Jmin/Jmax/S1-4/H1-4/I1-5 и прочие ключи AWG → amnezia{})
  ui/
    tray.go              скрытое главное окно + Shell_NotifyIcon (x/winsh), WM_APP-колбэк, TaskbarCreated
    menu.go              контекстное меню: Старт/Стоп, Профили ▸, Импорт из буфера, Импорт .conf…, Открыть папку профилей, Логи, Автозапуск, Выход
    logwnd.go            окно с read-only многострочным Edit, автопрокрутка, Копировать/Очистить
    icons.go             иконки (выкл / вкл / ошибка) из ресурсов
  elevate/
    elevate_windows.go   IsElevated, RelaunchElevated(args) через ShellExecuteEx runas
  autostart/             HKCU\...\Run (без tun) или задача в Планировщике с highest privileges (для tun)
  res/                   app.manifest (asInvoker, PerMonitorV2, common-controls v6), .ico, .syso через go-winres
  Makefile               build (windows/amd64), check (go vet под GOOS=windows)
```

## Этапы

1. **Подготовка.** `git submodule update --init submodules/*` в sing-box-lx. go.mod с `replace` на ядро и все 4 сабмодуля (replace из зависимости не наследуются). Проверить, что `GOOS=windows GOARCH=amd64 go build` проходит с выбранными тегами. Проверить, как sing-tun подключает wintun: встроенная DLL или `wintun.dll` рядом с exe.
2. **Ядро (`core/`).** Свой реестр; `Runner` с состояниями Stopped/Starting/Running/Error; `Check` (парсинг + `box.New` без `Start`) перед запуском; лог-синк; корректный `Close` с таймаутом.
3. **Трей и меню (`ui/`).** Скрытое окно windigo, иконка трея, меню, переключение иконки по состоянию, всплывающие уведомления (balloon) об ошибках, обновление UI через `UiThread`.
4. **Профили и импорт.** Хранилище, шаблон, три импортёра с unit-тестами (сгенерированный JSON проходит `option.Options` unmarshal и `Check`).
5. **Повышение прав.** Профиль с `tun`, а процесс не повышен → `RelaunchElevated("--start", name)`, текущий экземпляр освобождает mutex и выходит. Отказ в UAC → уведомление, остаёмся в Stopped.
6. **Окно логов, автозапуск, системные мелочи.** Восстановление иконки после перезапуска explorer (`TaskbarCreated`), остановка ядра при logoff/shutdown (`WM_QUERYENDSESSION`).
7. **Сборка и проверка.** Makefile, ресурсы и манифест, сборка windows/amd64; ручная проверка на Windows (её нельзя выполнить из Linux): mixed, tun + wireguard/AWG, vless+xhttp/reality, ssh, rule_set.

## Риски / открытые вопросы

- Повышение прав перезапуском: после этого весь GUI работает с правами администратора до выхода. Альтернатива — отдельный повышенный дочерний процесс ядра с IPC — сложнее, оставлено на потом.
- Перезапуск с повышением не работает из `HKCU\Run` без UAC-запроса; для автозапуска tun-профиля нужна задача Планировщика (создаётся один раз из повышенного процесса).
- Форматы ссылок vless/xhttp не стандартизованы (параметры Xray `extra` в JSON) — импортируем распространённое подмножество, остальное правится в JSON.
- Тестировать сеть на Windows из этого окружения нельзя — только компиляция и unit-тесты импортёров/генерации конфига.

## Статус (2026-12-14)

Этапы 1–7 реализованы и собираются (`make build` → `dist/sing-box-win.exe`, `make test`, `make vet`). Отличия от исходной структуры: UI в пакете `app`, автозапуск и повышение прав — в `sys`, ресурсы генерирует `cmd/genres` (tc-hib/winres), иконки рисуются кодом (`icon`).

Не проверено (нужна Windows-машина): работа GUI и трея, UAC-перезапуск, TUN, реальные подключения vless/xhttp/reality, ssh, wireguard/AWG, rule_set, автозапуск через Планировщик.
