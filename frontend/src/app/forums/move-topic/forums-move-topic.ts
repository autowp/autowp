import type {OnInit} from '@angular/core';
import type {Topic} from '@grpc/spec.pb';

import {HttpErrorResponse, HttpStatusCode} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {ForumsApi} from 'app/forums/forums-api';
import {firstValueFrom, map} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';
import {forumId, moveSession, moveThemes} from '../move-themes';

const httpConflict: number = HttpStatusCode.Conflict;

@Component({
  selector: 'app-forums-move-topic',
  imports: [ResourceStatus, RouterLink],
  templateUrl: './forums-move-topic.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsMoveTopic implements OnInit {
  readonly #destroyRef = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #forumsApi = inject(ForumsApi);

  readonly #topicID = toSignal(this.#route.queryParamMap.pipe(map((params) => forumId(params.get('topic_id')))), {
    requireSync: true,
  });
  protected readonly session = moveSession();
  protected readonly pending = signal(false);
  protected readonly topicResource = rxResource({
    params: () => (this.session() ? {id: this.#topicID(), account: this.session()} : undefined),
    stream: ({params: {id}}) => (id ? this.#forumsApi.topic(id) : notFoundError()),
  });
  protected readonly topicData = computed(() =>
    this.topicResource.hasValue() ? this.topicResource.value() : undefined,
  );
  protected readonly themes = moveThemes(() => !!this.session());
  protected readonly source = computed(() =>
    this.themes.hasValue()
      ? this.themes.value().find((entry) => entry.theme.id === this.topicData()?.themeId)
      : undefined,
  );

  constructor() {
    effect(() => {
      if (isNotFoundError(this.topicResource.error())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FORUM_MOVE});
  }

  protected async selectTheme(topic: Topic.AsProtobufJSON, themeId: string) {
    const account = this.session();
    if (!account || this.pending() || this.topicResource.isLoading() || topic.themeId === themeId) return;
    this.pending.set(true);
    try {
      await firstValueFrom(this.#forumsApi.updateTopic(topic, {themeId}));
    } catch (error) {
      this.#toastService.handleError(error);
      if (
        error instanceof HttpErrorResponse &&
        error.status === httpConflict &&
        account === this.session() &&
        !this.#destroyRef.destroyed &&
        this.#topicID() === topic.id
      ) {
        this.topicResource.reload();
      }
      this.pending.set(false);
      return;
    }
    if (account === this.session() && !this.#destroyRef.destroyed && this.#topicID() === topic.id) {
      await this.#router.navigate(['/forums/topic', topic.id]);
    }
    this.pending.set(false);
  }
}
