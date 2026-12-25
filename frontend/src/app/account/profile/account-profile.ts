import type {OnInit} from '@angular/core';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpClient, HttpErrorResponse} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {form, FormField, submit} from '@angular/forms/signals';
import {environment} from '@environment/environment';
import {DeleteUserPhotoRequest, MeRequest, UpdateUserRequest, User, UserFields} from '@grpc/spec.pb';
import {UsersClient} from '@grpc/spec.pbsc';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {TimezoneService} from '@services/timezone';
import {UserService} from '@services/user';
import {browserWindow} from '@utils/browser-window';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import Keycloak from 'keycloak-js';
import {RemarkModule} from 'ngx-remark';
import {firstValueFrom, map, of, tap} from 'rxjs';

import {extractFieldViolations, fieldViolations2InvalidParams} from '../../grpc';
import {ToastsService} from '../../toasts/toasts.service';
import {AccountContactsEditor} from '../contacts-editor/account-contacts-editor';
@Component({
  selector: 'app-account-profile',
  imports: [ResourceStatus, FormField, InvalidParamsPipe, RemarkModule, AccountContactsEditor],
  templateUrl: './account-profile.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountProfile implements OnInit {
  readonly #http = inject(HttpClient);
  readonly #languageService = inject(LanguageService);
  readonly #keycloak = inject(Keycloak);
  readonly #auth = inject(AuthService);
  readonly #profiles = inject(UserService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #timezone = inject(TimezoneService);
  readonly #toastService = inject(ToastsService);
  readonly #usersClient = inject(UsersClient);
  readonly #window = browserWindow();

  protected readonly settingsInvalidParams = signal<InvalidParams>({});
  protected readonly photoInvalidParams = signal<InvalidParams>({});

  protected readonly changingPhoto = signal(false);

  protected readonly changeProfileUrl =
    environment.keycloak.url.replace(/\/$/, '') + '/realms/' + environment.keycloak.realm + '/account/#/personal-info';

  protected readonly timezoneResource = rxResource({stream: () => this.#timezone.timezones$});

  protected readonly languages: {name: string; value: string}[] = environment.languages.map((language) => ({
    name: language.name,
    value: language.code,
  }));

  readonly #authUser = this.#auth.user;
  protected readonly userResource = rxResource({
    params: () => this.#authUser(),
    stream: ({params}) =>
      params
        ? this.#usersClient
            .me(
              new MeRequest({
                fields: new UserFields({
                  contacts: true,
                  img: true,
                  language: true,
                  timezone: true,
                  votesLeft: true,
                  votesPerDay: true,
                }),
              }),
            )
            .pipe(
              tap({
                error: (error: unknown) => {
                  this.#toastService.handleError(error);
                },
              }),
            )
        : of(undefined),
  });
  protected readonly user = computed(() => (this.userResource.hasValue() ? this.userResource.value() : undefined));

  protected readonly votesPerDay = computed(() => +(this.user()?.votesPerDay ?? 0) || 0);
  protected readonly votesLeft = computed(() => +(this.user()?.votesLeft ?? 0) || 0);
  readonly #changedPhoto = signal<undefined | {id: string; removed: boolean}>(undefined);
  protected readonly photoResource = rxResource({
    params: () => {
      const user = this.user();
      const change = this.#changedPhoto();
      return change?.id === user?.id ? change : undefined;
    },
    stream: ({params}) =>
      params.removed
        ? of(null)
        : this.#usersClient
            .me(new MeRequest({fields: new UserFields({img: true})}))
            .pipe(map((user) => user.img ?? null)),
  });
  protected readonly photo = computed(() => {
    if (this.#changedPhoto()?.id !== this.user()?.id) return this.user()?.img;
    return this.photoResource.hasValue() ? this.photoResource.value() : undefined;
  });

  readonly #model = linkedSignal(() => ({
    language: this.user()?.language ?? '',
    timezone: this.user()?.timezone ?? '',
  }));
  readonly #savedSettings = linkedSignal(() => ({
    language: this.user()?.language ?? '',
    timezone: this.user()?.timezone ?? '',
  }));
  protected readonly form = form(this.#model);

  constructor() {
    effect(() => {
      const user = this.#authUser();
      if (user === null && this.#window)
        void this.#keycloak.login({locale: this.#languageService.language, redirectUri: this.#window.location.href});
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT_PROFILE});
  }

  private showSavedMessage() {
    this.#toastService.success($localize`Data saved`);
  }

  protected sendSettings(id: string) {
    void submit(this.form, async () => {
      this.settingsInvalidParams.set({});
      const settings = this.#model();
      const saved = this.#savedSettings();
      const paths = (['language', 'timezone'] as const).filter((key) => settings[key] !== saved[key]);
      if (!paths.length) return;

      try {
        await firstValueFrom(
          this.#usersClient.updateUser(
            new UpdateUserRequest({
              updateMask: new FieldMask({paths}),
              user: new User({
                id,
                language: this.#model().language || undefined,
                timezone: this.#model().timezone || undefined,
              }),
            }),
          ),
        );
        if (this.user()?.id === id) this.#savedSettings.set(settings);
        this.#profiles.invalidate(id);
        this.showSavedMessage();
      } catch (error: unknown) {
        if (error instanceof GrpcStatusEvent) {
          const fieldViolations = extractFieldViolations(error);
          this.settingsInvalidParams.set(fieldViolations2InvalidParams(fieldViolations));
          if (fieldViolations.length === 0) {
            this.#toastService.handleError(error);
          }
        } else {
          this.#toastService.handleError(error);
        }
      }
    });
  }

  protected async changePhoto(id: string, input?: HTMLInputElement) {
    const file = input?.files?.item(0);
    if (this.changingPhoto() || this.photoResource.isLoading() || (input && !file)) return;
    this.changingPhoto.set(true);
    this.photoInvalidParams.set({});
    try {
      if (file) {
        const body = new FormData();
        body.append('photo', file);
        await firstValueFrom(this.#http.post('/api/user/' + id + '/photo', body));
      } else {
        await firstValueFrom(this.#usersClient.deleteUserPhoto(new DeleteUserPhotoRequest({id})));
      }
      this.#profiles.invalidate(id);
      this.#changedPhoto.set({id, removed: !file});
      this.showSavedMessage();
    } catch (error: unknown) {
      const body = error instanceof HttpErrorResponse ? (error.error as null | {invalid_params?: InvalidParams}) : null;
      if (body?.invalid_params?.['photo']) this.photoInvalidParams.set(body.invalid_params);
      else this.#toastService.handleError(error);
    } finally {
      if (input) input.value = '';
      this.changingPhoto.set(false);
    }
  }
}
