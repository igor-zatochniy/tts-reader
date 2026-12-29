# Folio | Audiobook TTS Reader

Слухайте книжки, статті й нотатки голосами Windows, Supertonic 3 або Google Chirp 3 HD. Бібліотека й позиція читання зберігаються на комп’ютері. Вибираючи Google, ви надсилаєте йому текст уривків для озвучення.

![Бібліотека Folio з шістьма книжками та плеєром](docs/folio.png)

## Перший запуск

Відкрийте `Folio.exe` на Windows 10/11 x64 з Microsoft Edge WebView2 Runtime. За замовчуванням Folio використовує Windows PowerShell і встановлені голоси SAPI. Встановлювати Go для читання не потрібно.

1. Натисніть **Play book** для першої з шести англомовних книжок або **Add book** для власної. Можна перетягнути файл TXT чи MD у кодуванні UTF-8 (до 16 МіБ) або вставити текст. Markdown читається як звичайний текст.
2. Виберіть голос, темп і гучність. **Read along** підсвічує речення за подіями голосу. Ручна прокрутка зупиняє стеження, **Back to voice** повертає до поточного речення. Натисніть назву розділу в плеєрі, щоб перейти до іншого.
3. **Voice and speed → Preview voice** дає послухати уривок із новими налаштуваннями. Голос і темп зберігаються окремо для кожної книги. Під час зміни голосу, темпу чи довжини фрагмента Folio зберігає паузу або продовжує з останнього відомого слова. Синтезатору може знадобитися кілька секунд на запуск. Після звичайної зупинки чи закриття читання починається з останнього незавершеного фрагмента.
4. Під час прослуховування можна переглядати інші обкладинки без зупинки книги. Кнопка розгортання відкриває повноекранний плеєр. У режимі читання доступні чотири теми, три шрифти, ширина колонки та міжрядковий інтервал.

[Повноекранний плеєр](docs/cinema.png) · [Режим читання](docs/reading.png)

## Як повернутися до потрібного місця

- Під час запуску Folio відкриває останню прослухану книгу. У **Settings** можна ввімкнути повтор попереднього речення після перерви від 30 хвилин.
- Folio знаходить заголовки «Chapter 1», «Chapter One», «Розділ перший», «Глава 2», «Частина III», епілоги та заголовки Markdown.
- Натисніть **Chapter** або **Book** біля шкали, щоб перемикатися між розділом і цілою книгою. Наведіть курсор на шкалу для перегляду тексту. Кілька швидких натискань **±15** об’єднуються в один перехід. Кнопка зі зворотною стрілкою біля закладки повертає до попереднього місця. Час і крок перемотування приблизні.
- У **Read along** перейдіть клавішею Tab до тексту. ← і → переходять між реченнями, ↑ і ↓ між абзацами. Enter повторює речення, пробіл ставить на паузу або продовжує читання. Пробіл і стрілки працюють і після натискання кнопок мишею, а стрілки на шкалі книги переходять приблизно на 15 секунд. У **Reading appearance → Focus** можна виділити одне, три чи п’ять речень.
- Клавіша **B** або кнопка закладки зберігає позицію з цитатою і приблизним часом. У **Bookmarks** можна додати назву й нотатку, а після видалення натиснути **Undo**.
- Щоб змінити назву, автора, стиль чи зображення обкладинки імпортованої книги, натисніть олівець на банері. Folio зберігає локальну копію обкладинки у форматі JPEG. Оригінал залишається без змін.
- У **Folio.exe** відкрийте **Mini player** на нижній панелі. Значок монітора перемикає режим поверх інших вікон, **Esc** відновлює попередній розмір. Показ речення можна вимкнути в **Settings**. Системні кнопки Windows для відтворення, паузи, зупинки й переходу на ±15 секунд залежать від підтримки пристрою. Таймер працює, доки панель відкрита.

Якщо голос Windows пропускає незнайому мову, Folio зупиняє читання та пропонує змінити голос. Для української чи російської можна вибрати один із двох додаткових рушіїв нижче.

Folio зберігає копії імпортованих текстів у `%LOCALAPPDATA%\tts-reader\library`. Однаковий текст використовує одну копію. **Settings → Remove this book** видаляє вибрану імпортовану копію після підтвердження, але не оригінал чи позицію відтворення. Пошкоджену копію можна так само видалити або відновити, додавши книгу ще раз. Якщо пошкоджено файл позиції, Folio зберігає його поруч і повертається до останнього місця, яке пам’ятають налаштування. Закладки, нотатки й назви мають резервну копію `preferences.backup.json`; повторний запуск Folio показує вже відкрите вікно. CLI читає оригінальний шлях і має окрему позицію. Вікно програми зупиняє відтворення під час закриття. Для CLI та API використовуйте `tts-reader-windows-amd64.exe`.

[Джерела видань](editions/README.md) · [Ліцензії залежностей](ui/assets/licenses.txt)

## Supertonic 3 та Google Chirp 3 HD

Відкрийте **Voice and speed → Speech engine**, виберіть рушій, мову й голос. **Preview voice** читає короткий уривок поточної книги. **Apply** зберігає вибір для книги. Обидва рушії підтримують паузу, зміну гучності й темпу. Позиція підсвічування приблизна, її обчислено за тривалістю звуку. Після зупинки Folio повертається до початку незавершеного уривка.

### Supertonic 3 · офлайн

1. Установіть 64-бітний Python 3.11–3.14 із командою `python` у PATH. Відкрийте PowerShell у каталозі проєкту. Сценарій [Install-Supertonic.ps1](scripts/Install-Supertonic.ps1) можна також зберегти окремо й запустити з його каталогу.
2. Запустіть `.\scripts\Install-Supertonic.ps1` із кореня проєкту або `.\Install-Supertonic.ps1` з каталогу завантаження. Перший запуск потребує інтернету для Python-пакетів і [моделі Supertonic 3](https://huggingface.co/Supertone/supertonic-3) обсягом близько 395 МБ. Ваги та їхня ліцензія зберігаються окремо від застосунку.
3. Виберіть **Supertonic 3 · Offline** і один із голосів M1–M5 або F1–F5. Folio запускає локальний процес із вимкненим автоматичним завантаженням. Інтернет для читання не потрібен. Модель завантажується в пам’ять при першому уривку сеансу.

Типовий каталог ізольованого середовища — `%LOCALAPPDATA%\Folio\Supertonic3`. Для іншого розташування встановіть `FOLIO_SUPERTONIC_HOME` на той самий абсолютний локальний шлях для сценарію та Folio. Залиште Python установленим. Якщо інсталяцію перервано, повторіть запуск сценарію.

### Google Chirp 3 HD · онлайн

1. У проєкті Google Cloud увімкніть оплату й Cloud Text-to-Speech API. Перевірте [тарифи](https://cloud.google.com/text-to-speech/pricing) та налаштуйте [Google Cloud CLI](https://docs.cloud.google.com/text-to-speech/docs/authentication).
2. Виконайте `gcloud auth application-default login`, потім `gcloud auth application-default set-quota-project PROJECT_ID`, замінивши PROJECT_ID на ідентифікатор проєкту. Folio читає локальні облікові дані типу `authorized_user` і оновлює токен під час читання. Для тимчасового доступу можна передати `FOLIO_GOOGLE_ACCESS_TOKEN` і `FOLIO_GOOGLE_PROJECT` у середовище процесу. Такий токен автоматично не оновлюється.
3. Виберіть **Google Chirp 3 HD · Online**, наприклад Charon або Kore. Підтвердьте надсилання тексту для цієї книги на час сеансу. Прослуховування прикладу також використовує API. Ключі й токени не вводяться в інтерфейс Folio.

Голоси в API мають ідентифікатори на кшталт `supertonic:uk:F1` або `chirp:ru:Charon`. Мови — `uk` і `ru`. У CLI й API явний вибір `chirp:` дозволяє передавання тексту без діалогу підтвердження. Якщо немає підключення чи доступу, Folio зупиняється й зберігає місце. Автоматичного переходу з локальної озвучки на хмарну немає.

## Платформа

Застосунок використовує Windows SAPI через PowerShell і призначений для Windows 10/11. Контейнерний запуск у Docker або Kubernetes/minikube не є коректною runtime-моделлю для цього проєкту, бо Linux-контейнер не має доступу до Windows SAPI та desktop audio session.

## Можливості

- Озвучення тексту голосами Windows SAPI, Supertonic 3 та Google Chirp 3 HD.
- Старт із збереженої byte-позиції або з указаної фрази.
- Потокове читання книги через `StreamingChunkReader` без попереднього розбиття всього файлу в пам'яті.
- Розбиття тексту на фрагменти з урахуванням UTF-8, byte-offset прогресу і меж речень.
- Збереження прогресу після кожного фрагмента, при TTS-помилці та при `Ctrl+C`.
- Прив'язка progress-файлу до конкретної книги через version, book size і повний streaming SHA-256 fingerprint; повторне збереження того самого тексту не скидає позицію.
- Міжпроцесний lease не дозволяє двом екземплярам застосунку одночасно перезаписувати progress однієї книги.
- Зберігання progress за замовчуванням у user cache (`%LOCALAPPDATA%\tts-reader\progress` на Windows), а не поруч із книгою.
- Валідація файлу прогресу, `-chunk`, `-tts-timeout` і UTF-8 меж перед відновленням читання.
- Timeout для кожного TTS-фрагмента, щоб несправний Windows SAPI/audio stack не блокував CLI назавжди.
- Регресійні тести для failure scenarios без запуску реального TTS.
- Benchmarks і profiling workflow для порівняння повного pre-split підходу зі streaming chunk generation.
- Локальний REST API режим із JSON endpoints, SSE-подіями, browser dashboard і OpenAPI contract.

## Архітектура читання

```text
Book file
  ↓
StreamingChunkReader
  ↓
Chunk{Text, StartByte, EndByte}
  ↓
Windows SAPI TTS
  ↓
Save EndByte progress
  ↓
Next chunk
```

## Вимоги

- Windows 10/11.
- Книга у кодуванні UTF-8. Поодинокі пошкоджені байти замінюються на `�` і не зупиняють читання; файли в UTF-16, Windows-1251 та інших кодуваннях відхиляються (`book_not_utf8` у HTTP API).
- Для збірки: Go 1.26.12 або сумісний patched toolchain, для значка Windows також потрібен `windres` із MinGW-w64.
- Windows PowerShell із доступом до `System.Speech`. Для Folio та `serve` потрібен дозволений `Add-Type` для вбудованого адаптера подій .NET.
- Книги на локальному fixed disk або RAM disk. UNC, mapped network drives, device paths та знімні носії не підтримуються; мережеву книгу спочатку потрібно перенести на локальний диск.

Перевірка fingerprint скасовується через context. Якщо драйвер завис усередині файлового I/O, caller повертається після скасування, але worker закриє handle лише після повернення I/O. Одночасно допускається не більше чотирьох inspection workers; очікування вільного slot також можна скасувати. Це не гарантія примусового переривання несправного драйвера.

## Releases

GitHub Release створюється автоматично після push tag у форматі `v*`:

```powershell
git tag v0.1.0
git push origin v0.1.0
```

Workflow `.github/workflows/release.yml` збирає обидві версії для Windows amd64 і додає до Release чотири файли:

```text
Folio.exe
Folio.exe.sha256
tts-reader-windows-amd64.exe
tts-reader-windows-amd64.exe.sha256
```

Публікація відбувається через `draft → upload → download/verify → publish`. Workflow перевіряє SHA256 кожного артефакту та відповідність remote tag перевіреному commit. Збій upload залишає чернетку; rerun може замінювати файли лише в чернетці. Уже опублікований Release перевіряється без зміни його assets; для іншої збірки потрібен новий tag `vMAJOR.MINOR.PATCH`.

Перевірка checksum після завантаження:

```powershell
Get-FileHash .\tts-reader-windows-amd64.exe -Algorithm SHA256
Get-Content .\tts-reader-windows-amd64.exe.sha256
```

## Запуск із вихідного коду

Віконна версія та CLI:

```powershell
pwsh -NoProfile -File scripts/Build-Windows.ps1
.\dist\Folio.exe
```

Прочитати локальний файл через CLI:

```powershell
go run . read -book book.txt
```

Legacy запуск без subcommand також підтримується:

```powershell
go run . -book book.txt
```

Локальний HTTP API:

```powershell
go run . serve
```

За замовчуванням API слухає тільки loopback-адресу і друкує одноразовий token для керування:

```text
Local TTS API listening on http://127.0.0.1:8080/?token=<token>
```

## Приклади

```powershell
go run . read -book "C:\Books\novel.txt"
```

```powershell
go run . read -book book.txt -start "Розділ 3" -voice "Microsoft Irina Desktop"
```

```powershell
go run . read -book book.txt -chunk 400
```

```powershell
go run . read -book book.txt -tts-timeout 45s
```

## Local REST API

`serve` режим перетворює CLI на локальний керований TTS service:

```text
CLI / Browser
  ↓
Local Go API
  ↓
StreamingChunkReader
  ↓
Windows SAPI
  ↓
Windows Audio
```

Вбудована browser-панель доступна за URL, який друкує `serve`:

```text
http://127.0.0.1:8080/?token=<token>
```

OpenAPI contract:

```text
api/openapi.yaml
http://127.0.0.1:8080/api/openapi.yaml
```

`api/openapi.yaml` є джерелом істини для HTTP DTO. Типи `AddBookRequest`, `StartPlaybackRequest`, `SetPositionRequest`, `Book`, `Voice`, `PlaybackState`, `PlaybackEvent` та `ErrorResponse` генеруються в `internal/httpapi/types.gen.go` за допомогою закріпленої версії `oapi-codegen`. TTS backend ізольований через `TTSEngine`, тому HTTP handlers і тести не залежать від реального Windows audio.

Security model:

- HTTP server приймає тільки loopback bind, наприклад `127.0.0.1:8080` або `localhost:8080`.
- Middleware перевіряє `Host` і `Origin`, щоб стороння browser-сторінка не могла керувати локальним TTS service.
- `POST`, `PUT`, `PATCH`, `DELETE` і дорогий `GET /api/v1/voices` потребують token через `X-TTS-Token`; query token дозволений тільки для browser dashboard SSE-з'єднання `GET /api/v1/events`.
- Dashboard переносить query token у `sessionStorage`, прибирає його з адресного рядка та відновлює після refresh у межах поточної browser session.
- HTTP API не приймає `save_file` і не повертає абсолютні filesystem paths; progress-файл є внутрішньою деталлю застосунку.
- Повторна реєстрація того самого канонічного book path повертає наявний `book_id` і оновлює файлові метадані без дублювання запису.
- Книга стартує тільки якщо файл не змінився після реєстрації: перевіряються size, modification time і повний streaming SHA-256 fingerprint.
- Progress відновлюється тільки якщо JSON належить цій самій книзі: перевіряються version, position unit, book size і book fingerprint. Після зміни тексту зареєструй книгу повторно та задай нову позицію через `PUT /api/v1/playback/position`.
- Progress-файл має одного writer: CLI або playback session утримує міжпроцесний lease до остаточного збереження позиції.
- Помилки API повертаються у структурованому форматі `{ "code": "...", "error": "..." }`; `Stop` повертає playback snapshot навіть якщо progress не вдалося зберегти.
- JSON endpoints перевіряють `Content-Type: application/json`, unknown fields, required fields, UTF-8 byte positions і межі `chunk_size`.

Endpoints:

| Method | Path | Опис |
| --- | --- | --- |
| `GET` | `/api/openapi.yaml` | OpenAPI 3.0.3 contract. |
| `GET` | `/api/v1/voices` | Голоси SAPI та підтримувані ідентифікатори обох додаткових рушіїв, зокрема до їх налаштування. Потрібен `X-TTS-Token`. |
| `POST` | `/api/v1/books` | Додати локальну книгу за file path. |
| `GET` | `/api/v1/books` | Список книг, зареєстрованих у поточному процесі. |
| `POST` | `/api/v1/playback` | Запустити читання книги. |
| `GET` | `/api/v1/playback` | Поточний стан playback. |
| `POST` | `/api/v1/playback/pause` | Призупиняє поточне озвучення. |
| `POST` | `/api/v1/playback/resume` | Продовжити читання. |
| `POST` | `/api/v1/playback/stop` | Зупинити читання і зберегти позицію. |
| `PUT` | `/api/v1/playback/position` | Змінити byte-позицію читання. |
| `GET` | `/api/v1/events` | Server-Sent Events stream. |

Приклад додавання книги:

```powershell
$token = "<token from serve output>"
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/api/v1/books `
  -Headers @{ "X-TTS-Token" = $token } `
  -ContentType 'application/json' `
  -Body '{"path":"C:\\Books\\novel.txt","title":"Novel"}'
```

Приклад запуску:

```json
{
  "book_id": "book-1",
  "voice": "Microsoft Irina Desktop",
  "rate": 0,
  "volume": 100,
  "chunk_size": 400
}
```

Playback state:

```json
{
  "state": "playing",
  "book_id": "book-1",
  "progress_percent": 47.32,
  "current_byte": 918234,
  "voice": "Microsoft Irina Desktop",
  "chunk_size": 400
}
```

Voices response:

```json
{
  "voices": [
    { "name": "Microsoft Irina Desktop" }
  ]
}
```

SSE event types:

```text
playback.snapshot
playback.started
chunk.started
speech.progress
progress.updated
playback.paused
playback.resumed
playback.stopping
playback.stopped
playback.finished
playback.failed
position.updated
```

Кожна SSE-подія має monotonic `seq` і SSE `id`. `chunk.started`, `speech.progress` та `progress.updated` є best-effort подіями: якщо клієнт не встигає читати потік, такі проміжні оновлення можуть бути пропущені. Lifecycle-події (`playback.failed`, `playback.finished`, `playback.stopped` тощо) не відкидаються мовчки: переповнений клієнт відключається, EventSource перепідключається і одразу отримує актуальний `playback.snapshot`. SSE stream також надсилає heartbeat comments.

## Прапорці CLI

| Прапорець | За замовчуванням | Опис |
| --- | --- | --- |
| `-book` | `book.txt` | Шлях до текстового файлу книги. |
| `-save` | user cache | Шлях до JSON-файлу прогресу; за замовчуванням `%LOCALAPPDATA%\tts-reader\progress\<path-sha256>.json`. |
| `-start` | empty | Фраза для старту, яка ігнорує збережену позицію після перевірки, що progress належить поточній книзі. Якщо фразу не знайдено, програма завершується з помилкою і не змінює progress. |
| `-voice` | empty | Точна назва SAPI або ідентифікатор із `/api/v1/voices`. Префікс `chirp:` дозволяє надсилання уривків у Google Cloud. |
| `-chunk` | `250` | Максимальний розмір фрагмента в символах. |
| `-tts-timeout` | `2m0s` | Максимальний час очікування одного TTS-фрагмента. |

Щоб продовжити читання зі старого progress-файлу, створеного поруч із книгою, передай його явно через `-save`.

На Windows ключ default progress використовує точне ім'я файла, нормалізоване файловою системою, без Unicode `ToLower`. Під час оновлення зі старої схеми ключів застосунок автоматично переносить лише сумісний progress після перевірки identity та UTF-8 позиції. Старий JSON залишається незмінним як резервна копія; наявний новий JSON завжди має пріоритет. Не запускай стару й нову версії паралельно під час переходу між схемами збереження.

Progress formats до v4 не відновлюються автоматично: попередні версії не містять усіх актуальних identity guarantees і тому відхиляються fail-closed як недостатньо прив'язані до поточного файла книги.

## Перевірки

```powershell
go mod verify
node --test ui/navigation.test.cjs ui/settings.test.cjs ui/keys.test.cjs
npx --yes @redocly/cli@2.38.0 lint api/openapi.yaml
go generate ./internal/httpapi
git diff --exit-code -- internal/httpapi/types.gen.go
go test ./...
go test -race ./...
go vet ./...
staticcheck ./...
govulncheck ./...
go build ./...
```

`golangci-lint` не є обов'язковою залежністю проєкту, але може запускатися додатково, якщо встановлений локально.

## Fuzzing

Проєкт має coverage-guided fuzz targets для складних UTF-8 і byte-offset сценаріїв:

- `FuzzChunkReader` — streaming chunk generation, malformed bytes, emoji, кирилиця, sentence boundaries.
- `FuzzUTF8Boundary` — перевірка byte-позицій на межах UTF-8 символів.
- `FuzzProgressLoad` — corrupted JSON progress і відновлення позиції.
- `FuzzStartPosition` — streaming-пошук стартової фрази.

`FuzzProgressLoad` для кожного input створює UTF-8 книгу та отримує її справжні size, mtime і SHA-256 через `InspectFile`. Спершу він обов'язково перевіряє точне відновлення byte-позиції та reset на EOF через `ProgressForBook`; після цього окремо перевіряє сирий JSON, не виправляючи його identity-поля. Помилка valid-restore branch завершує тест невдачею, а не раннім пропуском.

Швидкий smoke-run:

```powershell
go test -run '^$' -fuzz=FuzzChunkReader -fuzztime=10s
go test -run '^$' -fuzz=FuzzUTF8Boundary -fuzztime=10s
go test -run '^$' -fuzz=FuzzProgressLoad -fuzztime=10s
go test -run '^$' -fuzz=FuzzStartPosition -fuzztime=10s
```

Довший локальний прогін перед релізом, по дві хвилини на кожен target:

```powershell
go test -run '^$' -fuzz=FuzzChunkReader -fuzztime=2m
go test -run '^$' -fuzz=FuzzUTF8Boundary -fuzztime=2m
go test -run '^$' -fuzz=FuzzProgressLoad -fuzztime=2m
go test -run '^$' -fuzz=FuzzStartPosition -fuzztime=2m
```

Основні інваріанти: chunks відновлюють оригінальний валідний UTF-8 текст, кожен chunk валідний UTF-8, фінальна byte-позиція дорівнює розміру вхідного тексту, а відновлена позиція прогресу не потрапляє всередину UTF-8 символу і належить саме поточній книзі.

## Windows Desktop acceptance

Звичайні unit-тести не потребують аудіопристрою. Перед заморожуванням релізу в інтерактивній Windows 10/11-сесії окремо виконується opt-in перевірка:

```powershell
$env:RUN_WINDOWS_SAPI_SMOKE = '1'
go test . -run '^(TestWindowsSAPI.*Smoke|TestLiveWindowsVoice)$' -count=1 -v -timeout=2m
Remove-Item Env:RUN_WINDOWS_SAPI_SMOKE
```

Вона запускає голос Folio з подіями слів і паузою, discovery, реальний Unicode Speak, невідомий голос, timeout, а також Stop після ініціалізації SAPI другого chunk. Тест перевіряє завершення PowerShell і збереження останньої durable byte-позиції. Буде відтворюватися звук; його чутність на потрібному пристрої перевіряє користувач. Hosted CI не замінює цю desktop-перевірку.

## Benchmarks і profiling

Порівняння старого full-book chunking baseline зі streaming chunk generation:

```powershell
go test -bench=BenchmarkChunker -benchmem
```

Швидка перевірка benchmark suite без довгого прогону:

```powershell
go test -run '^$' -bench=BenchmarkChunker_ASCII_1MB -benchmem -benchtime=1x
```

CPU і memory profiles:

```powershell
go test -run '^$' -bench=BenchmarkChunker -benchmem -cpuprofile=cpu.out -memprofile=mem.out
```

Перегляд profile у браузері:

```powershell
go tool pprof -http=:8080 cpu.out
```

Benchmark matrix містить ASCII і UTF-8 книги розміром 1 MB, 10 MB і 100 MB. Основні метрики: `ns/op`, `B/op`, `allocs/op`, startup latency і peak memory через pprof.

Локальний reference run на Windows amd64, `go test -run '^$' -bench=BenchmarkChunker -benchmem -benchtime=1x`:

| Implementation | Book | Time/op | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: |
| Original | ASCII 100 MB | 3.263s | 559,658,016 | 291,306 |
| Streaming | ASCII 100 MB | 3.038s | 111,863,280 | 291,279 |
| Original | UTF-8 100 MB | 3.103s | 354,900,544 | 150,366 |
| Streaming | UTF-8 100 MB | 3.435s | 110,660,176 | 150,341 |

`B/op` показує виділення пам'яті за операцію benchmark, а не точний RSS процесу; для peak memory використовуй `-memprofile` і `go tool pprof`.

## CI

GitHub Actions workflow у `.github/workflows/ci.yml` запускається на `windows-latest` і перевіряє форматування, OpenAPI contract, актуальність згенерованих DTO, модулі, тести, race detector, `go vet`, `staticcheck`, `govulncheck` та збірку.

Окремий playback stress gate 30 разів запускає `internal/playback` та `internal/events` під race detector і перевіряє state/active invariants, single-owner finalization та порядок terminal SSE events.

Release workflow у `.github/workflows/release.yml` запускається на tags `v*`. Публікація залежить від verify, full-history secret scan і Windows fuzz matrix: усі чотири targets виконуються по дві хвилини на тому самому commit. Verify додатково запускає shuffled tests. CI та release gate перевіряють recovery публікації через `pwsh -NoProfile -File scripts/Test-PublishRelease.ps1` без звернень до GitHub.

## Файли користувача

`book.txt`, явно задані через `-save` файли `*.progress.json` і зібрані бінарні файли не мають потрапляти в репозиторій. Default progress зберігається поза робочим каталогом у user cache.

## Ліцензія

Проєкт поширюється за умовами MIT License. Деталі дивись у файлі `LICENSE`.
