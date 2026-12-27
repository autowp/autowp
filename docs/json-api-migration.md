# Переход веб-интерфейса на JSON API

Единица миграции — RPC. Сначала берём методы с наименьшим числом потребителей
во фронтенде. Считаем прямые вызовы и прослеживаем общие сервисы до компонентов:
один вызов в сервисе может обслуживать несколько экранов. Методы без потребителей
пропускаем. При равном числе потребителей начинаем с простых публичных запросов.
После переноса проверяем, остались ли вызовы метода через gRPC-Web.

Браузер и SSR обращаются к серверу через HTTP/JSON. Из proto-контракта для Angular
генерируются модели сообщений и коды ошибок. Веб-клиент использует Angular HttpClient.

Объект каталога по ID читается через `GET /api/v3/items/{id}`. В query передаются язык
и явно выбранные флаги, например `fields.nameHtml=true`. Поиск и списки всегда используют
`POST /api/v3/items/search`. Вложенные фильтры, выбор полей и пагинация передаются
в JSON-теле, поэтому их размер не влияет на длину URL. Оба метода учитывают права
пользователя. Меню категорий явно запрашивает анонимный результат.

В редакторах каталога список типов транспорта объекта загружается через
`GET /api/v3/items/{item_id}/vehicle-types`, родительская связь удаляется через
`DELETE /api/v3/items/{item_id}/parents/{parent_id}`. Оба запроса учитывают права пользователя.
Связи каталога читаются и редактируются через `/api/v3/items/{item_id}/parents`.
Для списка с вложенными фильтрами и полями используется `POST /api/v3/item-parents/search`,
для разрешения пути с полями конечного объекта — `POST /api/v3/catalogue/paths/resolve`.
PATCH связи принимает изменённые поля в `itemParent`, маску в `updateMask` и исходные
значения в `previous`. Изменённые переводы и их исходные значения передаются в теле
одной операции. Перенос связи и отдельные операции с переводами также доступны через JSON.

Главная получает автомобиль дня и подборку по характеристикам через публичные GET
`/api/v3/catalogue/vehicle-of-the-day` и `/api/v3/catalogue/top-specification-contributions`.
Новинки бренда и объекта возвращают `GET /api/v3/brands/{id}/new-items` и
`GET /api/v3/items/{id}/new-items`. Путь категории с полями конечного объекта
разрешается через `POST /api/v3/categories/paths/resolve`.

Создание и группировка используют `POST /api/v3/items`. При редактировании
`PATCH /api/v3/items/{id}` принимает только изменённые поля, маску строит шлюз.
Исходные типы транспорта передаются повторяющимся параметром `previousVehicleTypeIds`.
Координаты обновляются парой, включая нули, или удаляются через `"location": null`.

### Фотографии и рейтинги автомобилей

- Поиск фотографий всегда использует POST с protobuf JSON в теле. Для списка служит
  `/api/v3/pictures/search`, для одного снимка по фильтрам — `/api/v3/pictures/lookup`,
  для галереи — `/api/v3/pictures/gallery`, для поиска связей — `/api/v3/picture-items/search`.
  Длина списка ID и наличие пустых вложенных фильтров не меняют способ запроса.
  Чтение снимка по ID остаётся `GET /api/v3/pictures/{id}`, новых фотографий — `GET /api/v3/pictures/newbox`.
  Чтобы включить голоса модераторов, передайте `{"fields":{"pictureModerVotes":true}}`.
- Для фото и его связи PATCH передаёт изменённые поля, а исходные координаты
  и ракурс — в query. Шлюз строит маску по телу. Область `crop`, точка `point` и дата `takenDate` заменяются целиком: передавайте все компоненты, включая нули. Для удаления точки передавайте `{"point":null}`.
- Список рейтинга — `GET /api/v3/vehicle-rankings/items`. Запрос учитывает пользователя
  при подборе фотографий. Меню рейтинга остаётся публичным.

## Что уже переведено

| RPC | Экран | HTTP-запрос | Что ещё использовало gRPC-Web на момент переноса |
| --- | --- | --- | --- |
| `Articles.GetList` | Список статей | `GET /api/v3/articles?page=1&limit=10` | — |
| `Autowp.CreateFeedback`, `Autowp.GetReCaptchaConfig` | Обратная связь | `POST /api/v3/feedback?requestId=…`, `GET /api/v3/autowp/recaptcha-config` | — |
| `Articles.GetItemByCatname` | Карточка статьи | `GET /api/v3/articles/{catname}` | — |
| `Achievements.GetAchievementStats` | Каталог достижений | `GET /api/v3/achievements/statistics` | — |
| `Achievements.GetUserAchievements` | Награды и прогресс в профиле | `GET /api/v3/users/{user_id}/achievements` | — |
| `Statistics.GetAboutData` | О проекте | `GET /api/v3/project` | — |
| `Donations.GetTransactions` | Журнал пожертвований и блок на главной | `GET /api/v3/donations/transactions` | — |
| `Donations.GetVODData` | Календарь платного выбора автомобиля дня и проверка перед оплатой | `GET /api/v3/donations/vehicle-of-the-day` | Проверка автомобиля |
| `Statistics.GetPulse` | Пульс | `GET /api/v3/statistics/pulse?period=MONTH` | — |
| `Attrs.GetChartParameters`, `Attrs.GetChartData` | Графики характеристик | `GET /api/v3/specification-charts`, `GET /api/v3/specification-charts/{id}` | — |
| `Items.Item`, `Items.List` | Карточки, выбор и поиск объектов каталога | `GET /api/v3/items/{id}`, `POST /api/v3/items/search` | — |
| `Items.GetSpecs` | Справочник спецификаций | `GET /api/v3/items/specs` | — |
| `Map.GetPoints` | Карта, режим «Объекты» | `GET /api/v3/map/objects?bounds=…&language=ru` | — |
| `Autowp.GetTimezones` | Часовые пояса в профиле | `GET /api/v3/timezones` | — |
| `Pictures.GetPerspectivePages` | Справочник ракурсов модератора | `GET /api/v3/pictures/perspective-pages` | — |
| `Items.GetBrandVehicleTypes` | Фильтр хронологического списка бренда | `GET /api/v3/brands/{brand_id}/vehicle-types` | Поиск бренда и список автомобилей |
| `Items.GetTopCategoriesList` | Категории на главной | `GET /api/v3/categories/top?language=ru` | Новинки во всплывающем списке |
| `Items.GetTopFactoriesList` | Заводы на главной | `GET /api/v3/factories/top?language=ru` | Новинки во всплывающем списке |
| `Items.GetTwinsBrandsList` | Все бренды раздела «Близнецы» | `GET /api/v3/twins/brands?language=ru` | — |
| `Items.GetTopTwinsBrandsList` | Блок «Близнецы» на главной | `GET /api/v3/twins/brands/top?language=ru` | — |
| `Votings.GetVoting` | Страница опроса | `GET /api/v3/votings/{id}` | — |
| `Votings.Vote` | Отправка голоса | `POST /api/v3/votings/{id}/votes` | — |
| `Votings.GetVotingVariantVotes` | Кто голосовал | `GET /api/v3/voting-variants/{id}/voters?afterUserId=…` | — |

## Личный кабинет, форум и модерация

| Область | Что получает или меняет фронтенд через JSON |
| --- | --- |
| Пользователи и контакты | Профиль, поиск и пакетная загрузка имён, настройки, аватар, привязанные аккаунты, контакты, блокировки и согласия |
| Личные сообщения | Папки и счётчики, отправка с ключом повтора, удаление письма и очистка папки |
| Форум | Темы, разделы, создание, перенос и смена статуса темы |
| Модерация | Сводка меню, данные IP, источники трафика, списки разрешённых адресов и блокировок |
| Характеристики и каталог | Пользовательские значения и конфликты, дерево, внешние ссылки, переводы, подписка и пересчёт наследования |
| Фотографии | Учёт просмотров, голосование и шаблоны, операции над файлом, решение по замене и совпадению, счётчики кабинета |
| SSR | Перенаправление с короткой ссылки на снимок запрашивает канонический маршрут через JSON с прежним двухсекундным тайм-аутом |

В PATCH темы исходные раздел и статус идут в query, а новое значение — в теле.
Для контактов аналогично передаём `expectedContactsRevision`. Во всех трёх редакторах
(тема, профиль, источник трафика) шлюз выводит маску из JSON-тела PATCH.
Личные письма, почту и сводки модератора запрещено помещать в общий HTTP-кэш.
`UsersApi` сохраняет даты регистрации и последнего посещения в виде строк RFC 3339
из JSON. Шаблоны профиля и списка пользователей передают их напрямую в `date` и `timeAgo`.

## Обсуждения

| RPC | HTTP-запрос | Где используется |
| --- | --- | --- |
| `Comments.GetMessages` | `GET /api/v3/comments` | Обсуждения и ответы, профиль, журнал модерации, жалобы и обращения GDPR |
| `Comments.UpdateComment` | `PATCH /api/v3/comments/{id}` | Редактирование, удаление и восстановление комментария |
| `Comments.Add` | `POST /api/v3/comments` | Сообщения и ответы, в том числе с решением обращения |
| `Comments.VoteComment` | `PUT /api/v3/comments/{comment_id}/votes/me` | Голос текущего пользователя |
| `Comments.MoveComment` | `PUT /api/v3/comments/{comment_id}/discussion` | Перенос сообщения с проверкой исходной темы |
| `Comments.Subscribe`, `Comments.UnSubscribe` | `PUT` и `DELETE /api/v3/discussions/{type_id}/{item_id}/subscription` | Подписка на тему форума или фотографию |
| `Comments.View` | `PUT /api/v3/discussions/{type_id}/{item_id}/read-position` | Отметка о прочтении до показанного сообщения |

Список и отдельный комментарий возвращают один тип `CommentMessage.AsProtobufJSON`,
включая вложенные ответы. Для правки текста клиент передаёт `updateMask: "text"` и
`expectedText` в теле PATCH. Для восстановления передаёт `updateMask: "deleted"`
и исходную строку `deletedAt` в отдельном поле `expectedDeletedAt`. Сервер сверяет эту метку с датой удаления
в базе, чтобы восстановление из старой вкладки не отменило более позднее удаление.
При повторе отправки того же текста форма использует прежний `requestId`. Все 11 методов сервиса `Comments` доступны через REST.

## Пакет методов чтения без объектов Item и Picture

Проверяем типы запроса и ответа вместе с вложенными сообщениями. Поля `itemId`,
`pictureId` и специализированные структуры вроде точки на карте допустимы.
Меню рейтингов перешло на JSON в этом пакете, автомобили рейтинга — при миграции всего сервиса `Mosts`.

| RPC | Маршрут GET | Доступ |
| --- | --- | --- |
| `Items.GetTopBrandsList` | `/api/v3/brands/top` | Публичный |
| `Items.GetTopPersonsList` | `/api/v3/persons/top` | Публичный |
| `Items.GetBrands` | `/api/v3/brands` | Публичный |
| `Items.GetBrandSections` | `/api/v3/brands/{item_id}/sections` | Публичный |
| `Items.GetBrandIcons` | `/api/v3/brands/icons` | Публичный |
| `Items.GetItemsFirstChars` | `/api/v3/catalogue/initials` | С учётом пользователя |
| `Items.GetAlpha` | `/api/v3/catalogue/vehicle-initials` | С учётом пользователя |
| `Items.GetVehicleTypes` | `/api/v3/items/vehicle-types` | С учётом пользователя |
| `Items.GetContentLanguages` | `/api/v3/catalogue/languages` | Публичный |
| `Items.GetStats` | `/api/v3/catalogue/statistics` | С учётом пользователя |
| `Rating.GetUserRatingDetails` | `/api/v3/ratings/users/details` | Публичный |
| `Rating.GetUserPicturesRating` | `/api/v3/ratings/users/pictures` | Публичный |
| `Rating.GetUserCommentsRating` | `/api/v3/ratings/users/comments` | Публичный |
| `Rating.GetUserPictureLikesRating` | `/api/v3/ratings/users/picture-likes` | Публичный |
| `Rating.GetUserSpecsRating` | `/api/v3/ratings/users/specifications` | Публичный |
| `Mosts.GetMenu` | `/api/v3/vehicle-rankings/menu` | Публичный |
| `Attrs.ListAttributes` | `/api/v3/attrs/attributes` | С учётом пользователя |
| `Attrs.GetAttributeTypes` | `/api/v3/attrs/attribute-types` | Публичный |
| `Attrs.GetListOptions` | `/api/v3/attrs/list-options` | С учётом пользователя |
| `Attrs.GetZoneAttributes` | `/api/v3/attrs/zones/{zone_id}/attributes` | Публичный |
| `Attrs.GetZones` | `/api/v3/attrs/zones` | Публичный |
| `Attrs.GetValues` | `/api/v3/attrs/values` | С учётом пользователя |
| `Attrs.GetSpecifications` | `/api/v3/items/{item_id}/specifications` | Публичный |
| `Attrs.GetChildSpecifications` | `/api/v3/items/{item_id}/child-specifications` | Публичный |
| `Pictures.GetPerspectives` | `/api/v3/pictures/perspectives` | Публичный |
| `Pictures.GetCanonicalRoute` | `/api/v3/pictures/{identity}/canonical-route` | С учётом пользователя |
| `Pictures.GetInbox` | `/api/v3/pictures/inbox` | С учётом пользователя |
| `Map.GetPicturePoints` | `/api/v3/map/pictures` | Публичный |
| `Comments.GetCommentVotes` | `/api/v3/comments/{comment_id}/votes` | С учётом пользователя |
| `Comments.GetMessagePage` | `/api/v3/comments/{message_id}/page` | Публичный |
| `Comments.GetMessage` | `/api/v3/comments/{id}` | С учётом пользователя |
| `Log.GetEvents` | `/api/v3/events` | С учётом пользователя |
| `Text.GetText` | `/api/v3/texts/{id}` | С учётом пользователя |

Повторяющийся параметр передаём отдельными значениями одного ключа
(`userIds=7&userIds=9`). Во фронтенде пишем вложенные объекты, например `fields: {preview: true}`. Общий сериализатор формирует в URL путь к полю
(`fields.userVote=true`, `date.year=2026`). В редакторе комментария сохраняем наносекунды метки удаления: сервер сравнивает
её при восстановлении. Закрытые GET используют обычный токен, ответ шлюза
`private, no-store` и отключённый HTTP transfer cache.

## Стиль HTTP API

Новые маршруты именуем по ресурсам. Перед публикацией проверяем, подходит ли URL из
существующей аннотации для HTTP-клиента. Чтение коллекции или отдельного ресурса оформляем
через `GET`, создание — через `POST` коллекции, частичное обновление — через `PATCH`,
удаление — через `DELETE`. Идентификатор ресурса помещаем в путь, фильтры и пагинацию —
в параметры запроса. Для статистики достижений используем подресурс
`/achievements/statistics`: он содержит числа пользователей по кодам достижений.

Для обычного `PATCH` указываем в `body` поле ресурса. Тогда grpc-gateway сам строит
`FieldMask` по присланным полям, в том числе при передаче `false` или нуля.
У `UpdateComment` используется `body: "*"`: исходный текст для проверки конфликта
и ожидаемая дата удаления передаются рядом с ресурсом как `expectedText` и
`expectedDeletedAt`. Объект `comment` содержит только изменяемые поля.
В этом режиме клиент задаёт маску явно.

При переносе каждого метода указываем в `spec.proto` поведение его полей через
`google.api.field_behavior`: `REQUIRED` для обязательных входных полей, `OPTIONAL`
для необязательных, `OUTPUT_ONLY` для полей, которые заполняет только сервер.
Для общих сообщений учитываем все места их использования. Аннотации документируют
контракт, проверку значений выполняет обработчик.

## Как устроен первый этап

- Маршруты описаны аннотациями `google.api.http` в корневом `spec.proto`.
  `./protoc.sh` генерирует привязки grpc-gateway вместе с клиентами.
  Весь файл должен проходить генерацию, в том числе аннотации ещё не подключённых сервисов.
- Локальный nginx и production ingress уже передают `/api/` в Go.
  Gin снимает префикс `/api` перед передачей запроса в grpc-gateway.
  Публичную поверхность определяет регистрация сервисов в `internal/transport/http/jsongateway`.
  Gin допускает конкретные методы и пути. Это позволяет подключить часть сервиса `Autowp`.
- Для статей шлюз вызывает существующие Go-методы внутри процесса. Блокировки IP,
  учёт запросов и восстановление после паники обеспечивают HTTP middleware.
  gRPC-интерцепторы при прямом вызове пропускаются. Перед подключением сервиса с правами
  доступа нужно проверить передачу личности, полномочий и остальных обязательных проверок.
- Для чтения JSON в Angular используем `httpResource` со сгенерированным типом
  `AsProtobufJSON`. Общая функция `publicApiResource` задаёт адрес и режим авторизации
  публичного GET. Производные данные вычисляем через `computed`. Для чтений, которым нужны отмена, пакетирование или обработка нескольких ответов,
  сохраняем RxJS. Отправка формы использует
  `HttpClient.post` по действию пользователя.
  Имена полей — camelCase, идентификаторы int64 приходят строками, время — строкой RFC 3339.
  Список и карточка публичны, поэтому запросы обходятся без обновления токена Keycloak.
- Для SSR адрес API указывает на внутренний HTTP-порт Go, в браузере — на origin сайта.
  Это позволяет сопоставить запросы через существующий `HTTP_TRANSFER_CACHE_ORIGIN_MAP`.
  При переходе с `rxResource` на `httpResource` отдельный `id` для гидратации не нужен:
  Angular берёт ответ из HTTP transfer cache по ключу запроса, который учитывает URL и параметры.
  SSR пересылает `X-Forwarded-For` во внутренний JSON API. Go определяет IP посетителя через
  `Gin.ClientIP()`, который учитывает заголовок только от доверенного прокси. Gin и нативный
  gRPC доверяют сети `trusted-network` и loopback (`127.0.0.0/8`, `::1/128`) для локального SSR.
- При отсутствии статьи шлюз возвращает HTTP 404. Страница выставляет 404 и при SSR;
  при временной ошибке остаётся доступен локальный повтор запроса.

## Обратная связь

Аннотация `body: "feedback"` помещает в JSON только поля сообщения. Соседнее поле
`requestId` передаётся параметром URL. Форма повторяет тот же ключ при повторе того же
сообщения. POST исключён из кэша передачи SSR. Конфигурация CAPTCHA запрашивается после
требования сервера; для этого публичного GET токен не нужен.

Для POST используется обычная HTTP-аутентификация. Обработчик получает проверенного
пользователя и IP из Gin с учётом доверенных прокси. Ошибки полей, включая CAPTCHA,
приходят в JSON как `google.rpc.BadRequest` в массиве `details`.

## Графики характеристик

В карте значений по годам `protoc-gen-ng` указывает тип protobuf-сообщения даже внутри
`AsProtobufJSON`. Для значений этой карты используем `AttrValueValue.AsProtobufJSON`.
Поле `type` приходит строкой (`INTEGER` или `FLOAT`), ключи годов в JSON тоже строковые.

## Карта

Leaflet передаёт границы в порядке запад, юг, восток, север. В режиме объектов
`HttpClient.get` включён в существующий поток событий карты: `switchMap` отменяет запрос
при смене режима или области просмотра. Язык берём из текущей версии сайта.

## Календарь автомобиля дня

Дату из JSON форматируем в UTC и для показа, и для параметра `date` в ссылке и платёжной форме.
Перед переходом к оплате клиент повторно получает календарь в обход кэша и параллельно проверяет
автомобиль. Переход возможен, пока выбранная дата свободна, автомобиль подходит, а цена совпадает
с суммой в форме.

## Голосования

Поле `canVote` зависит от аккаунта. При смене аккаунта страница заново запрашивает опрос.
Персональный ответ исключён из общего HTTP-кэша и Angular TransferCache. Список проголосовавших
публичен, курсор `nextAfterUserId` передаётся строкой в `afterUserId` следующей страницы.
При потере ответа клиент может один раз повторить тот же бюллетень. Сервер распознаёт повтор.

## Проверка SSR статей

Список и карточка используют `RenderMode.Server`. Проверили исходный HTML Express/Angular
на тестовых ответах API, исключив скрипты и сериализованный TransferState. В списке
на второй странице присутствовали название, описание и имя автора. В карточке были текст
статьи, комментарий и имя автора. Отдельно проверили цепочку Express → Go → тестовая
PostgreSQL: описание и ссылка были в HTML списка, тело статьи — в HTML карточки,
а неизвестный адрес вернул HTTP 404.

## Как проверять следующий этап

Сравните ответ JSON с ответом действующего RPC на одних данных. Проверьте пустую выборку,
ошибочные параметры, отсутствие объекта и поведение под разными ролями, если они влияют на ответ.
Для статей эти случаи с параметрами и статусами покрывает `TestArticlesJSON`.
При проверке браузера откройте прямую ссылку, дождитесь гидратации и перейдите на вторую
страницу списка. Проверьте запросы JSON, гидратацию и повтор после сбоя.
Добавьте в таблицу перенесённый вызов и запишите особенности, которые пригодятся следующему разделу.

## Обращения GDPR

Девять методов реестра обращений и кандидатов из `Autowp` и операция
`Items.SuppressAuthor` доступны под `/api/v3/gdpr`. Список и создание обращений
используют `/objections`, удаление — `/objections/{id}`. Исходный текст, затронутые
фотографии, подтверждение совпадения имени и кандидаты имеют собственные подресурсы.
Решение по кандидату записывается через `PUT /cleanup-candidates/{id}/resolution`,
снятие авторства запускается через `POST /authors/{item_id}/suppression`.

Все маршруты проходят серверную проверку прав. Чтения используют `private, no-store`
и отключают Angular HTTP transfer cache. Для проверки версии при подтверждении
совпадения и решении по кандидату клиент возвращает исходную строку времени из JSON
целиком, включая доли секунды.

## Жалобы на контент

Кнопка у фотографии или комментария и формы заявления и апелляции на `/copyright`
используют `POST /api/v3/content-reports`. Повтор той же отправки сохраняет
`requestId`. Ошибки полей, включая CAPTCHA, приходят в `google.rpc.BadRequest`.
Модератор читает очередь через `GET /api/v3/content-reports` и отправляет решение
через `PUT /api/v3/content-reports/{id}/resolution`. Шлюз возвращает HTTP 400 как
для ошибок валидации, так и для `FAILED_PRECONDITION`. Клиент проверяет код в теле
ответа, чтобы распознать уже открытую жалобу или решение другого модератора.
