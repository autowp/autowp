## Development server

Run `ng serve` for a dev server. Navigate to `http://localhost:4200/`. The app will automatically reload if you change any of the source files.

## Code scaffolding

Run `ng generate component component-name` to generate a new component. You can also use `ng generate directive|pipe|service|class|guard|interface|enum|module`.

## Build

Run `ng build` to build the project. The build artifacts will be stored in the `dist/` directory. Use the `-prod` flag for a production build.

## i18n

Run `./node_modules/.bin/ng extract-i18n --output-path src/locale` to extract translations

## Browser tests and coverage

From `frontend/`, run `npm run build:ui` once, then start the disposable login realm with `docker compose -f e2e/compose.yaml up -d`. Once `http://127.0.0.1:8180/auth/realms/autowp/.well-known/openid-configuration` responds, run `npm run test:ui`. Stop the realm with `docker compose -f e2e/compose.yaml down`. Rebuild after changing application code. The tests use the installed Google Chrome and port 8080 on loopback. Playwright runs with two workers in CI and one locally. To use two locally, run `npm run test:ui -- --workers=2`. The GitLab runner image supplies Chrome.

Playwright runs the built Angular application with server rendering. A local HTTP server supplies fixed JSON responses to SSR and to the browser. The suite covers brand catalogue navigation, picture previews, twins groups, category counts, switching vehicle rankings, opening an article, recovering from a failed request and submitting feedback. The account test opens a protected email page as a guest, signs in through the real Keycloak form and checks that the original page displays the signed-in user’s email. Its JSON profile fixture calls Keycloak UserInfo to validate the access token. The moderator scenario filters the inbox, edits a crop and checks it after reloading. The upload scenario starts a new upload during a batch licence change and checks which photos were updated. The discussion tests exercise concurrent edits and replies. The specification tests check value transfers, engine assignment and the change history. To run just the public gallery navigation scenarios, use `npm run test:ui -- scoped-gallery.spec.mjs`. Go gateway tests cover protobuf/JSON conversion separately.

Each Playwright worker signs in through Keycloak once per test user as needed. Later calls to `signIn` restore the realm cookies in the test’s isolated browser context and obtain a fresh token through SSO. An expired session prompts a new login. Use `signInWithForm` for scenarios that exercise sign-in, sign-out or reauthentication so they have a separate Keycloak session.

GitLab publishes JUnit results, screenshots on failure and Cobertura annotations. The frontend Sonar analysis imports `coverage/ui/lcov.info`. The UI test job prints separate line and branch coverage figures. A line can be covered even if one outcome of a conditional on it has never run. Both figures measure browser execution of TypeScript in `src/app` included in the English build. Unvisited lazy chunks count as uncovered. A route declaration can map to a single counted line even when several of its screens have separate lazy loaders. Use the individual Playwright assertions to see which navigation and save flows were verified. Templates, generated models, third-party packages and server execution are outside this metric. Source maps for this check are generated in `tmp/ui-build`.

## Further help

To get more help on the Angular CLI use `ng help` or go check out the [Angular CLI README](https://github.com/angular/angular-cli/blob/master/README.md).
