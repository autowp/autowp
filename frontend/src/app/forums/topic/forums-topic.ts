import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  CommentsSubscribeRequest,
  CommentsType,
  CommentsUnSubscribeRequest,
  GetThemeRequest,
  GetTopicRequest,
  Topic,
} from '@grpc/spec.pb';
import {CommentsClient, ForumsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {getForumsThemeTranslation} from '@utils/translations';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {firstValueFrom, map} from 'rxjs';

import {Comments} from '../../comments/comments/comments';
import {ToastsService} from '../../toasts/toasts.service';
import {MESSAGES_PER_PAGE} from '../forums.module';
import {forumId} from '../move-themes';
@Component({
  selector: 'app-forums-topic',
  imports: [ResourceStatus, RouterLink, Comments],
  templateUrl: './forums-topic.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsTopic {
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  protected readonly auth = inject(AuthService);
  readonly #toastService = inject(ToastsService);
  readonly #comments = inject(CommentsClient);
  readonly #grpc = inject(ForumsClient);

  protected readonly pending = signal(false);
  protected readonly limit = MESSAGES_PER_PAGE;
  protected readonly authenticated = this.auth.authenticated;
  readonly #session = computed(() => {
    const account = this.auth.account();
    return account === undefined ? undefined : {account, roles: this.auth.roles()};
  });
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly CommentsType = CommentsType;

  readonly #topicID = toSignal(this.#route.paramMap.pipe(map((params) => params.get('topic_id') ?? '')), {
    requireSync: true,
  });

  protected readonly topicResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    // Suffixed with the topic id read once at construction time - see the identical note on
    // PersonsPerson.itemResource in app/persons/person/persons-person.ts.
    id: `forums-topic-${this.#topicID()}${this.auth.account() ?? ''}-${this.auth.roles()?.join('-') ?? ''}`,
    params: () => this.#session() && {session: this.#session(), topicID: this.#topicID()},
    stream: ({params: {topicID}}) =>
      forumId(topicID) ? this.#grpc.getTopic(new GetTopicRequest({id: topicID})) : notFoundError(),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so themeResource's params() and the effect/breadcrumb below don't blow up
  // on a non-NOT_FOUND topicResource error (surfaced generically by the template instead).
  protected readonly topicData = computed(() =>
    this.topicResource.hasValue() ? this.topicResource.value() : undefined,
  );

  readonly #themeId = computed(() => this.topicData()?.themeId);
  protected readonly themeResource = rxResource({
    id: `forums-topic-theme-${this.#topicID()}${this.auth.account() ?? ''}-${this.auth.roles()?.join('-') ?? ''}`,
    params: () => (this.#themeId() ? {themeId: this.#themeId(), session: this.#session()} : undefined),
    stream: ({params: {themeId}}) => this.#grpc.getTheme(new GetThemeRequest({id: themeId})),
  });

  // Same reasoning as topicData above - this is used unguarded in the breadcrumb, which has no
  // error-check of its own for themeResource.
  protected readonly themeData = computed(() =>
    this.themeResource.hasValue() ? this.themeResource.value() : undefined,
  );

  constructor() {
    effect(() => {
      if (isNotFoundError(this.topicResource.error())) {
        this.#notFound.report();
        return;
      }

      const topic = this.topicData();
      if (topic) {
        this.#pageEnv.set({
          pageId: PageId.FORUM_TOPIC,
          title: topic.name,
        });
      }
    });
  }

  protected async toggleSubscription(topic: Topic) {
    if (this.pending() || this.topicResource.isLoading()) return;
    this.pending.set(true);
    const params = {itemId: topic.id, typeId: CommentsType.FORUMS_TYPE_ID};
    try {
      const request = topic.subscription
        ? this.#comments.unSubscribe(new CommentsUnSubscribeRequest(params))
        : this.#comments.subscribe(new CommentsSubscribeRequest(params));
      await firstValueFrom(request);
      if (this.topicData() === topic)
        this.topicResource.set(Object.assign(new Topic(), topic, {subscription: !topic.subscription}));
    } catch (error) {
      this.#toastService.handleError(error);
    } finally {
      this.pending.set(false);
    }
  }

  protected getForumsThemeTranslation(id: string): string {
    return getForumsThemeTranslation(id);
  }
}
