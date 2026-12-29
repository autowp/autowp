# Frontend agent instructions

## Build and test

Run these commands from `frontend/`.

```sh
npm ci
ng serve                                 # dev server
ng build --configuration production      # production build (also: npm run build)
ng lint                                  # eslint, includes Angular template rules
npm run lint:root                        # tracked JS and JSON outside frontend, excluding skills and lockfiles
node --test scripts/gateway-models.test.mjs  # after running ./protoc.sh from the repository root
npm run lint:rules                       # tests for the local ESLint rules
npm run knip                             # unused files, exports and dependency checks
npm run lint:i18n                        # verify language mappings, extracted messages and XLF translations
npx stylelint "src/**/*.scss"
```

For `rxResource` data that varies with authentication or permissions, include the relevant
signals from `params` in the SSR transfer `id`. When authentication only gates a request for
shared public data, document why a fixed key is safe at the call site.

When adding a language, keep the code and locale pair in `chart/values.yaml` and
`chart/values.schema.json` in sync with
all three Angular environments. The code selects a Go language in `goautowp/defaults.yaml`
and its JSON catalog. The locale selects the Angular production build and XLF translation.
The source locale uses `messages.xlf`. The local serve configuration can use a subset.

Clear generated `frontend/dist` before running `ng lint`. Avoid moving build outputs to
`/tmp` on tmpfs because retained copies consume RAM and swap. Keep `dist` excluded from
the root frontend tsconfig so type-aware ESLint skips declarations in copied assets.
On memory-constrained Linux hosts, use a memory-limited cgroup for the whole process
tree and set `NG_BUILD_MAX_WORKERS=1` for builds. A Node heap limit only covers part of
the total memory used by the build.

Run frontend builds and lint sequentially. Never run `ng build` / `npm run build` and
`ng lint` / `npm run lint` at the same time.

## Browser tests and coverage

- For changes to a user journey or fixes to a browser regression, extend the closest Playwright
  scenario in `e2e/` when it can catch the regression. Assert the result a user sees after the
  action. For an SSR regression, also check the initial HTTP response. Use the existing Node
  tests in `scripts/` for isolated logic such as JSON conversion.
- Import `test` from `e2e/browser.mjs` so the scenario uses the isolated network and contributes
  browser coverage. Put JSON responses needed during SSR in the local test server. For sign-in,
  use the disposable Keycloak realm and verify the return to the requested private page.
- Run the affected scenario against the current UI build. On a memory-constrained machine, leave
  the build and browser run to CI if needed. Report test discovery (`--list`) separately from a
  passing run. See [Browser tests and coverage](README.md#browser-tests-and-coverage) for commands.
- Use the full CI run to compare coverage between changes. GitLab receives JUnit and Cobertura;
  Sonar imports LCOV. The line percentage measures browser execution of `src/app` TypeScript
  in the English build, including unvisited lazy chunks in the denominator. Use uncovered paths
  to find important missing scenarios. SSR output and template behaviour need explicit assertions.

## Architecture

- Angular 22 standalone app with SSR: `main.ts` (browser bootstrap), `main.server.ts` +
  `server.ts` (Express SSR entry), `app.config.ts` / `app.config.server.ts` split
  client/server providers, `app.routes.ts` / `app.routes.server.ts` split client/server routing.
- Regenerate `src/grpc/` with `npm run proto:generate`. Use `@grpc/models` for JSON responses
  and enum constants. Each message has one type. Factories such as `Item.create()` initialize drafts of that same type.
  Its factories return plain objects that survive Angular SSR transfer.
- Derive sparse JSON requests from the models in `@grpc/models`. For profile PATCH use `Partial<Pick<User, UserPatchField>>`. For picture PATCH, use
  `PicturePatch` from `@grpc/http-types`. Preserve absent keys and explicit
  `null` so the gateway can infer the mask. Read preconditions from the request type.
- **`src/app/api-error.ts`** handles HTTP/JSON gateway errors, including errors wrapped by Angular resources.
  Form validation reads JSON field violations using `src/app/utils/json-field-violations.ts`.
- **`src/app/<domain>/`** — one directory per feature area (cars, items, pictures, forums,
  comments, users, moder, catalogue, ...), each roughly mirroring a backend gRPC service.
- Path aliases (see `tsconfig.json`): `@grpc/*` → `src/grpc/*`, `@services/*` →
  `src/app/services/*`, `@utils/*` → `src/app/utils/*`, `@environment/*` → `src/environments/*`.
- Uses ng-bootstrap (Bootstrap 5) for UI, Keycloak (`keycloak-angular`/`keycloak-js`) for auth,
  Leaflet for maps, Monaco editor and `marked`/`remark` for markdown editing, Chart.js for charts.
- i18n implemented using angular/i18n. Command `ng extract-i18n --output-path src/locale` extracts
  tokens for internationalization into `messages.xlf` file. Each time frontend code was changed check for
  new internationalization tokens and translate them into other `messages.*.xlf files`

## Conventions

- **Component naming** — follow the Angular 2025 style: `UserProfile` in `user-profile.ts`,
  with matching `user-profile.html` and `user-profile.scss`. Omit the `Component` suffix.
  Choose descriptive names such as `UserLink` or `MapPage` when a shorter name conflicts with
  a domain/API type. Keep existing selectors stable when renaming.
- **Class member order** — declare fields before the constructor and methods. Preserve field
  initialization order; do not sort fields by visibility or alphabetically. ESLint checks the
  groups with `local-angular/member-order` (arrow functions remain fields); the generic
  `@typescript-eslint/member-ordering` and `perfectionist/sort-classes` rules stay disabled.
- **Component template API** — use `protected` for members used only by the component and its
  template. Inputs, outputs, models and methods called by consumers remain public. Check callers
  before narrowing visibility; this distinction is reviewed manually.
- **Naming checks** — the local ESLint `local-angular/component-names` rule checks component class,
  filename and colocated template/style names. Run `npm run lint:rules` when changing lint rules.
- **ESLint suppressions** — name the rule and explain the exception after ` -- ` on the directive
  itself. Prefer `eslint-disable-next-line` and remove unused directives and redundant inline settings.

- **`preserveWhitespaces: false`** — set globally in `tsconfig.json`'s `angularCompilerOptions`
  (Angular's SSR recommendation); no component overrides it, and none should. When a template edit
  drops an inline gap that used to come from template whitespace, restore it with `&ngsp;` (a
  single significant space between bare text and an element) or, for repeated inline lists / icon
  rows, a Bootstrap spacing utility — never by re-adding `preserveWhitespaces: true`. Common
  trigger: a `<ng-container i18n>Label:</ng-container>` immediately followed on the next line by an
  element or an `@if`/`@else` block collapses to no gap, and two adjacent `@if`/`@else` blocks
  render with no gap between them either — fix with `&ngsp;`.
- **SSR-safe not-found / redirects** — a routed component that finds its URL has no content must
  call `inject(NotFoundService).report()` (`src/app/services/not-found.ts`), never
  `router.navigate(['/error-404'])` from an `effect()` or lifecycle hook: an imperative navigation
  fired mid-render is not honoured by Angular SSR (`whenStable()` can serialize the router outlet
  mid-transition, producing a blank page instead of the 404). `report()` flips a signal
  `App` reads to render `<app-page-not-found>` in place of `<router-outlet>` and sets
  `RESPONSE_INIT.status = 404` under SSR, working identically client/server. Likewise a
  **data-dependent redirect** (e.g. canonical-URL normalisation) belongs in a `CanActivateFn`
  returning `new RedirectCommand(router.createUrlTree(route), {replaceUrl: true})`, not an
  imperative `router.navigate()` from an `effect()` — see `pictureCanonicalGuard`
  (`src/app/picture/picture-canonical.guard.ts`). Config-level redirects
  (`{path: '**', redirectTo: 'error-404'}`) and guard/resolver redirects work fine under SSR since
  they resolve before the component tree is built.
- **Spacing** — prefer Bootstrap utility classes (`me-1`/`me-2`, `ms-1`, `gap-1`, `d-flex
  flex-wrap gap-2`) in the template over a component `styles`/`styleUrl` rule with
  `margin-inline-end` & co.
- **i18n text** — put `i18n` on a `<ng-container i18n>` wrapping just the text, not on an element
  that prettier might reflow onto multiple lines (adding a class can push a `<button i18n>` past
  printWidth 120). A wrapped element's leading/trailing whitespace can leak into the extracted
  message and change its id, orphaning the translation. Do not pin lines with `<!-- prettier-ignore -->`.
- **Page ids** — `src/app/services/page-id.ts` (`PageId` enum) names every CMS page id the app
  refers to. Use `PageId.*` in `pageEnv.set({pageId})`, the account sidebar, and route `data`, never
  a bare number. `src/app/services/pages.ts` is the trimmed page hierarchy (only `PageId` members,
  used for menu active-state via `PageService.isDescendant$`).
- **`ItemRequest`/`GetTreeRequest` need `language`** — any call requesting localized `ItemFields`
  (`nameHtml`, `nameText`, `nameDefault`, `fullName`, ...) or `GetTreeRequest` must pass
  `language: this.#languageService.language`, otherwise the response falls back to a
  non-localized/default-language rendering (e.g. an unlocalized "pr." instead of "н.в." in a
  title). Copy an existing sibling call in the same file rather than constructing the request
  from scratch.
- **int64 proto fields arrive as strings** — the JSON gateway renders proto `int64` as a TS
  `string`, so an "unset" id is the literal string `"0"`, which is truthy in JS. Guard with an
  explicit `!== '0'` check, not a bare truthiness check, when treating such a field as
  present/selected.
