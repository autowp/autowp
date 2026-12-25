import type {OnInit} from '@angular/core';
import type {Theme} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';
import type {RouteParam} from '@utils/route-param';

import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  signal,
  untracked,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {CreateTopicRequest, GetThemeRequest, Topic} from '@grpc/spec.pb';
import {ForumsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getForumsThemeTranslation} from '@utils/translations';
import {submissionKey} from 'app/comments/submission';
import {
  extractFieldViolations,
  fieldViolations2InvalidParams,
  hasGrpcStatus,
  isNotFoundError,
  notFoundError,
} from 'app/grpc';
import {ToastsService} from 'app/toasts/toasts.service';
import {StatusCode} from 'grpc-web-client/statuscode';
import {RemarkModule} from 'ngx-remark';
import {firstValueFrom} from 'rxjs';

import {forumId} from '../move-themes';
@Component({
  selector: 'app-forums-new-topic',
  imports: [ResourceStatus, RouterLink, FormField, InvalidParamsPipe, RemarkModule],
  templateUrl: './forums-new-topic.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsNewTopic implements OnInit {
  readonly #destroyRef = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  protected readonly auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #forums = inject(ForumsClient);

  #key = submissionKey();
  readonly #model = signal({
    message: '',
    moderator_attention: false,
    name: '',
    subscription: false,
  });
  protected readonly nameLength = computed(() => Array.from(this.#model().name.trim()).length);
  protected readonly messageLength = computed(() => Array.from(this.#model().message.trim()).length);
  protected readonly form = form(this.#model, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
    validate(path.name, () => validateText(this.nameLength(), 100));
    validate(path.message, () => validateText(this.messageLength(), 16384));
  });
  protected readonly invalidParams = signal<InvalidParams>({});

  readonly themeId = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? null : (forumId(value ?? null) ?? null)),
  });

  protected readonly themeResource = rxResource({
    params: () => ({themeID: this.themeId(), account: this.auth.account(), roles: this.auth.roles()}),
    stream: ({params: {themeID}}) => {
      if (!themeID) {
        return notFoundError();
      }
      return this.#forums.getTheme(new GetThemeRequest({id: themeID}));
    },
  });

  protected readonly authenticated = this.auth.authenticated;

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so the breadcrumb in the template doesn't blow up on a non-NOT_FOUND
  // themeResource error (surfaced generically by the template instead).
  protected readonly themeData = computed(() =>
    this.themeResource.hasValue() ? this.themeResource.value() : undefined,
  );

  constructor() {
    effect(() => {
      this.auth.account();
      this.themeId();
      untracked(() => {
        this.#key = submissionKey();
        this.form().reset({message: '', name: '', subscription: false, moderator_attention: false});
        this.invalidParams.set({});
      });
    });

    effect(() => {
      if (this.themeData()?.disableTopics || isNotFoundError(this.themeResource.error())) {
        this.#notFound.report();
      }
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FORUM_NEW_TOPIC});
  }

  protected submit(theme: Theme) {
    if (theme.disableTopics) return;
    void submit(this.form, async () => {
      this.invalidParams.set({});

      try {
        const response = await firstValueFrom(
          this.#forums.createTopic(
            new CreateTopicRequest({
              requestId: this.#key({theme: theme.id, ...this.#model()}),
              message: this.#model().message,
              moderatorAttention: this.#model().moderator_attention,
              topic: new Topic({
                name: this.#model().name,
                subscription: this.#model().subscription,
                themeId: theme.id,
              }),
            }),
          ),
        );
        if (this.#destroyRef.destroyed || this.themeData() !== theme) return;
        void this.#router.navigate(['/forums/topic', response.id]);
      } catch (error: unknown) {
        if (this.#destroyRef.destroyed || this.themeData() !== theme) return;
        if (hasGrpcStatus(error, StatusCode.INVALID_ARGUMENT)) {
          const fieldViolations = extractFieldViolations(error);
          this.invalidParams.set(fieldViolations2InvalidParams(fieldViolations));
        } else {
          this.#toastService.handleError(error);
        }
      }
    });
  }

  protected getForumsThemeTranslation(id: string): string {
    return getForumsThemeTranslation(id);
  }
}

function validateText(length: number, limit: number) {
  if (!length) return {kind: 'required'};
  return length > limit ? {kind: 'tooLong'} : undefined;
}
