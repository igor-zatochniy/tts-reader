# Архітектура

## Коротко

`tts-reader` має два режими:

1. локальний CLI;
2. локальний HTTP API з SSE-подіями та браузерною панеллю.

Основний потік виконання побудований так:

```mermaid
flowchart LR
  HTTP[HTTP запит] --> API[HTTP API handlers]
  API --> PM[PlaybackManager]
  PM --> CR[StreamingChunkReader]
  CR --> TTS[Windows SAPI]
  TTS --> PM
  PM --> PS[ProgressStore]
  PM --> EB[EventBroker]
  EB --> SSE[SSE клієнти]
```

## Потік даних

## Межі пакетів

Доменна логіка розділена на окремі internal packages:

- `internal/book` відповідає за модель книги, in-memory registry, абсолютні шляхи та file identity checks.
- `internal/chunk` містить streaming reader, smart chunk boundaries, UTF-8 byte-boundary helpers і пошук стартової фрази.
- `internal/progress` відповідає за JSON progress format, прив'язку progress до книги, міжпроцесний lease й атомарну заміну progress-файла.
- `internal/tts` містить TTS interfaces, voice model і function-based engine adapter.
- `internal/events` містить generic event broker з backpressure policy.
- `internal/playback` збирає book, chunk, progress, tts та events у playback state machine.
- `internal/httpapi` містить DTO, згенеровані з `api/openapi.yaml`; handlers перетворюють ці transport types на доменні запити.

Root package лишається application layer:

- CLI parsing і режим `read`;
- локальний HTTP API;
- dashboard;
- platform entrypoints для Windows SAPI.

Це дає реальні компіляторні межі: HTTP handlers не мають доступу до приватних полів `PlaybackManager`, progress package не знає про HTTP, generic event broker не знає про playback snapshot, OpenAPI DTO не містять доменної логіки, а Windows SAPI adapter залежить лише від `internal/tts`.

Низькорівневі adversarial-тести, які перевіряють stale sessions, durable position і race invariants, живуть поруч із state machine в `internal/playback`.

### HTTP -> playback engine -> chunk reader -> Windows SAPI

- HTTP handlers приймають запити `POST /api/v1/playback`, `POST /api/v1/playback/pause`, `POST /api/v1/playback/resume`, `POST /api/v1/playback/stop` і `PUT /api/v1/playback/position`.
- Handlers викликають `PlaybackManager`.
- `PlaybackManager` керує станом відтворення, вибирає стартову позицію, запускає `StreamingChunkReader` і передає кожен chunk у TTS engine.
- `PlaybackManager` зберігає доменну помилку та `error_code`, а HTTP layer перетворює їх у публічний текст відповіді.
- На Windows TTS engine викликає PowerShell з `System.Speech`, а текст передається через `stdin`. Folio та `serve` використовують один процес на сесію. Команди та дані розділені: `speech/worker.ps1` отримує текст і назву голосу в Base64, а не як виконуваний код. `read` використовує окремий процес на фрагмент.

## Хто володіє goroutine

### HTTP server goroutine

- `runServe` запускає `server.ListenAndServe()` у окремій goroutine.
- Життєвий цикл цієї goroutine завершується через `server.Shutdown(...)`.

### Playback goroutine

- `PlaybackManager.Start` створює окрему goroutine для `play(...)`.
- Саме ця goroutine читає chunks, викликає TTS і зберігає progress.
- `Stop` скасовує session context, чекає завершення `session.done` і тільки потім завершує сесію.

### SSE goroutine

- SSE handler не створює фонову goroutine для delivery.
- Він лише підписується на `EventBroker` і блокується в request context.
- Коли клієнт закриває вкладку або сервер завершується, `r.Context()` спрацьовує, підписка закривається, канал клієнта відписується.

## Pause / Resume / Stop

### Pause

- У Folio та `serve` контролер чекає підтвердження паузи від Windows SAPI без блокування mutex стану. Після підтвердження `Pause` змінює стан на `paused`; час паузи не витрачає таймаут фрагмента.
- `speech.progress` передає тимчасову UTF-8 позицію слова в `spoken_byte`. Значення `current_byte` зберігає семантику підтвердженої позиції фрагмента. Події слів не змінюють прогрес на диску.
- Playback goroutine перевіряє стан через `waitUntilPlayable(...)` і чекає на `sync.Cond`.
- Перед кожним викликом TTS уже прочитаний chunk проходить через `admitChunk(...)` під mutex менеджера. Якщо `Pause` переміг у цій точці, chunk не втрачається, а чекає на `Resume` і лише тоді передається engine.
- Відтворення не створює нову сесію, а лише тимчасово зупиняється.

### Resume

- `Resume` повертає стан у `playing`.
- `cond.Broadcast()` будить playback goroutine.
- Далі читання chunk продовжується з поточної позиції.

### Зміна позиції та параметрів у Folio

- Панель надсилає один авторизований запит `POST /library/restart` для активної книги. `RestartContext` утримує чергу керування до завершення переходу й перевіряє ідентифікатор книги, параметри та межу UTF-8 перед зупинкою. За відсутності явної позиції використовується останнє відоме слово або початок поточного фрагмента.
- Лише явний перехід задає `resumeAt` для фінального запису під наявним lease. Нова сесія проходить звичайну перевірку файлу й прогресу. Якщо книга була на паузі, сесія стартує в стані `paused` і не передає текст рушію до Resume. Звичайний Stop та обробка помилок зберігають попередню семантику.
- Команда `POST /library/preview` запускає окремий короткий зразок, не завантажує прогрес і не пише його на диск. Панель призупиняє активне читання на час зразка.
- Для шкали панель індексує кожне 32-ге слово. Після восьми секунд мовлення вона уточнює крок перемотування за подіями слів. Оцінка залежить від вимови й пауз. Точні переходи за закладками та реченнями завжди використовують байтові позиції.
- Мініплеєр змінює розмір і порядок того самого вікна WebView2. У збірці Windows x64 Folio реєструє System Media Transport Controls для свого HWND. Системні кнопки передають до панелі лише визначені команди. На екран блокування передається назва Folio, без тексту книги.
- У `library/preferences.json` профілі книг зберігаються за ключем вмісту, поряд із закладками та нотатками. Ліміт налаштувань становить 1 МіБ. Для окремих файлів прогресу залишається ліміт 64 КіБ. Обкладинки зберігаються в `<key>.jpg` та доступні панелі за токеном через `/library/cover`.
- Панель надсилає налаштування з `If-Match` тієї версії, яку прочитала. Якщо файл змінило інше вікно, сервер відповідає `412`, а панель зливає зміни (`ui/assets/settings.js`) та повторює запис. Назва й нотатка однієї закладки зберігаються незалежно. Якщо обидва вікна змінили те саме поле, залишається останнє збережене значення. Перевірка й запис виконуються під міжпроцесним lease.
- До успішного читання налаштувань панель нічого не записує. Сервер перевіряє синтаксис JSON і структуру закладок, списків книг та профілів. Під час запису справна попередня версія потрапляє в `preferences.backup.json`, а пошкоджена — в `preferences.damaged.json`. Пошкоджений файл не замінює справну резервну копію.
- Повторний запуск `Folio.exe` знаходить іменований mutex і показує вже відкрите вікно.

### Речення

- `internal/chunk/sentence.go` ділить текст для голосу, `ui/assets/navigation.js` — для підсвічування, переходів і Focus. Обидві реалізації враховують скорочення («Mr.», «вул.», ініціали), репліки з авторською мовою та перенесені рядки. Спільні приклади містить `testdata/sentences.json`.
- Панель підбирає межі сторінок за початком речення з урахуванням сусіднього тексту. Зсув обмежений, щоб довгі рядки без пунктуації не зупиняли гортання. Початкові пробіли перед першим заголовком входять до першого розділу.
- Фрагмент закінчується кінцем речення, а якщо речення довше за ліміт — крапкою з комою, двокрапкою чи тире, потім комою, потім пробілом.

### Stop

- Очікування черги керування у `StartContext`, `SetPositionContext` та `Stop` враховує скасування context; прострочений запит не змінює стан після звільнення черги.
- `Stop` переводить сесію у `stopping`, скасовує session context і викликає `TTSEngine.Stop(...)` лише один раз.
- `Stop` не очищає `active` і не створює terminal snapshot: цим одноосібно володіє session finalizer.
- Finalizer зберігає durable position, атомарно очищає `active`, встановлює `lastErr`, формує snapshot і публікує `playback.stopped`.
- Якщо `Stop` не дочекався завершення до timeout, він повертає transient `ErrStopping` і не змінює сесію повторно; після фактичного завершення goroutine finalizer переводить стан у `stopped` без timeout-помилки.
- `BeginShutdown` встановлює shutdown boundary під mutex стану та не очікує довгий file I/O незавершеного `Start`. Перед створенням сесії `Start` повторно перевіряє цю boundary під тим самим mutex, а фінальний `Stop` не чекає `controlMu`, який може залишатися зайнятим таким I/O.

## Як закриваються SSE-клієнти

- SSE клієнт підписується через `PlaybackManager.SubscribeEvents()`.
- Реєстрація клієнта та постановка початкового `playback.snapshot` у його чергу виконуються атомарно; live event не може випередити initial snapshot.
- Підписка повертає канал подій і `unsubscribe`.
- На виході з handler підписка завжди закривається через `defer unsubscribe()`.
- Для коректного завершення сервера `BaseContext` від `http.Server` скасовується через `cancelServe()`, тому відкриті SSE-запити виходять без зависання shutdown.
- Кожна подія має monotonic `seq`, який також записується як SSE `id`.
- Новий SSE клієнт одразу отримує `playback.snapshot` з актуальним станом.
- Зміна playback state, створення snapshot і передача події broker виконуються під одним `PlaybackManager.mu`, тому подія зі старим active state не може отримати sequence після `playback.stopping`.
- `chunk.started` і `progress.updated` є best-effort подіями, тому їх можна пропустити при backpressure.
- Lifecycle-події не відкидаються мовчки: якщо клієнт не встигає читати і його канал переповнений, broker закриває цей клієнт, після чого браузерний `EventSource` перепідключається та отримує новий snapshot.
- SSE handler періодично надсилає heartbeat comments, щоб довге з'єднання не виглядало мертвим для клієнта або проміжного proxy.

## Де і коли зберігається прогрес

Прогрес зберігається в таких точках:

1. після кожного успішно озвученого chunk;
2. після `Stop`;
3. після помилки читання;
4. після помилки TTS;
5. після panic у CLI;
6. після завершення книги прогрес скидається в `0`.

Реалізація зберігання локальна:

- `ProgressStore.Save(...)` пише JSON у user cache (`%LOCALAPPDATA%\tts-reader\progress` на Windows) за SHA-256 канонічного book path;
- атомарна заміна файла використовується, щоб не отримати напівзаписаний progress;
- на Windows заміна повторюється до 0,63 с, якщо файл тимчасово утримує інший процес, наприклад антивірус;
- CLI або playback session утримує міжпроцесний lease до фінального запису, тому для однієї книги завжди є лише один writer;
- `Load(...)` перевіряє version, UTF-8 межі, розмір і повний streaming SHA-256 fingerprint книги, щоб progress не можна було випадково застосувати до іншого тексту.

На Windows `EvalSymlinks` відновлює фактичний регістр імен, а ключ книги зберігає цей результат без Unicode case folding. Це розрізняє, зокрема, `İstanbul.txt` та `istanbul.txt`, але залишає один ключ для ASCII-аліасів того самого файла.

Якщо нового default progress ще немає, `ReadForBook` перевіряє legacy path зі старим ключем. Виклик відбувається під lease нового файла, а читання legacy додатково захищене його lease. Перенесення використовує ту саму атомарну заміну, що й Save, лише після перевірки повної identity та byte boundary. Чужий legacy progress не переноситься, не змінюється і не заважає новій книзі почати читання. Наявний новий файл, навіть некоректний, не підміняється старою копією. Старі версії застосунку не слід запускати паралельно з новою після переходу: вони продовжують використовувати старі імена progress-файлів.

## Чому позиція вимірюється в байтах

Позиція зберігається в байтах, а не в rune-індексах, бо:

- `os.File.Seek(...)` працює з байтовими зміщеннями;
- UTF-8 має змінну довжину rune;
- прогрес потрібно відновлювати точно навіть після зміни книги;
- `isFileUTF8Boundary(...)` може перевірити, чи байтова позиція не потрапляє всередину rune;
- один і той самий файл можна читати частинами без повного завантаження в пам’ять.

Це дозволяє:

- уникати повторного озвучення частини символу;
- коректно працювати з кирилицею, emoji та іншими UTF-8 даними;
- відновлювати читання з тієї ж байтової межі після перезапуску.
