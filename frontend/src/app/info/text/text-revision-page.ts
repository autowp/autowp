import type {OnInit} from '@angular/core';
import type {GetTextResponse} from '@grpc/spec.pb';
import type {DiffEditorModel} from 'ngx-monaco-editor-v2';

import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, NavigationEnd, Router, RouterLink} from '@angular/router';
import {AuthService, Role} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {DiffEditorComponent} from 'ngx-monaco-editor-v2';
import {distinctUntilChanged, filter, map, startWith} from 'rxjs';

import {UserLink} from '../../user/user/user-link';

function validId(value: string) {
  return /^[1-9]\d{0,18}$/.test(value) && BigInt(value) <= 9_223_372_036_854_775_807n;
}

function model(text: string | undefined): DiffEditorModel {
  return {code: text ?? '', language: 'text/markdown'};
}

@Component({
  selector: 'app-info-text',
  imports: [RouterLink, UserLink, ResourceStatus, DiffEditorComponent],
  templateUrl: './text-revision-page.html',
  styleUrl: './text-revision-page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TextRevisionPage implements OnInit {
  readonly #jsonApi = inject(JsonApi);
  readonly #userService = inject(UserService);
  readonly #route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #moder = inject(AuthService).hasRole(Role.MODER);

  protected readonly options = {
    originalEditable: false,
    readOnly: true,
    theme: 'vs-dark',
  };

  readonly #location = toSignal(
    this.#router.events.pipe(
      filter((event) => event instanceof NavigationEnd),
      startWith(null),
      map(() => ({
        id: this.#route.snapshot.paramMap.get('id') ?? '',
        revision: this.#route.snapshot.queryParamMap.get('revision') ?? '0',
      })),
      distinctUntilChanged((a, b) => a.id === b.id && a.revision === b.revision),
    ),
    {requireSync: true},
  );

  protected readonly textResource = rxResource({
    params: () => {
      const moder = this.#moder();
      return moder === undefined ? undefined : {...this.#location(), moder};
    },
    stream: ({params: {id, revision}}) => {
      if (!validId(id) || (revision !== '0' && !validId(revision))) return notFoundError();
      return this.#jsonApi.get<GetTextResponse.AsProtobufJSON>(`texts/${encodeURIComponent(id)}`, {revision});
    },
  });

  protected readonly data = computed(() => {
    if (!this.textResource.hasValue()) return undefined;
    const {current, prev, next} = this.textResource.value();
    return {
      current,
      prev: this.#moder() && prev?.revision !== '0' ? prev : undefined,
      next: this.#moder() && next?.revision !== '0' ? next : undefined,
      currentModel: model(current?.text),
      prevModel: model(prev?.text),
    };
  });

  protected readonly usersResource = rxResource({
    params: () => this.data(),
    stream: ({params: {current, prev}}) => this.#userService.getUserMap$([current?.userId ?? '0', prev?.userId ?? '0']),
  });

  protected readonly users = computed(() => (this.usersResource.hasValue() ? this.usersResource.value() : undefined));

  constructor() {
    effect(() => {
      if (isNotFoundError(this.textResource.error())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.INFO_TEXT});
  }
}
