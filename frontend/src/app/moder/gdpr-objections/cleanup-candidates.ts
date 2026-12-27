import type {WritableSignal} from '@angular/core';
import type {CommentMessages, GdprObjectionCleanupCandidate} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, required, submit, validate} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {GdprObjectionCleanupCandidateEntityType} from '@grpc/spec.pb';
import {AuthService, Role} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {validID} from '@utils/route-param';
import {firstValueFrom, map} from 'rxjs';

import {ToastsService} from '../../toasts/toasts.service';
import {GdprApi} from './gdpr-api';

interface Candidate {
  readonly candidate: GdprObjectionCleanupCandidate.AsProtobufJSON;
  readonly resolved: WritableSignal<boolean>;
  readonly resolving: WritableSignal<boolean>;
}

@Component({
  selector: 'app-cleanup-candidates',
  imports: [FormField, RouterLink, ResourceStatus],
  templateUrl: './cleanup-candidates.html',
  styleUrl: './cleanup-candidates.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CleanupCandidates {
  readonly #api = inject(GdprApi);
  readonly #jsonApi = inject(JsonApi);
  readonly #toasts = inject(ToastsService);
  readonly #auth = inject(AuthService);
  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  readonly objectionId = input.required<string>();
  protected readonly pictureType =
    GdprObjectionCleanupCandidateEntityType[
      GdprObjectionCleanupCandidateEntityType.GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COPYRIGHTS_TEXT_PICTURE
    ];
  protected readonly commentType =
    GdprObjectionCleanupCandidateEntityType[
      GdprObjectionCleanupCandidateEntityType.GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COMMENT
    ];
  protected readonly cursors = signal<string[]>([]);
  protected readonly candidatesResource = this.#api.candidates(() => {
    const beforeId = this.cursors().at(-1);
    return beforeId && this.isModer() && this.#auth.account() ? {beforeId, objectionId: this.objectionId()} : undefined;
  });
  protected readonly page = computed(() => {
    if (!this.candidatesResource.hasValue()) return undefined;
    const response = this.candidatesResource.value();
    return {
      items: (response.items ?? []).map((candidate): Candidate => ({
        candidate,
        resolved: signal(!!candidate.resolveTime),
        resolving: signal(false),
      })),
      next: response.nextBeforeId,
    };
  });
  protected readonly commentsResource = rxResource({
    params: () => {
      const ids = new Set(
        this.page()
          ?.items.filter(({candidate}) => candidate.entityType === this.commentType)
          .map(({candidate}) => candidate.entityId),
      );
      return ids.size ? [...ids] : undefined;
    },
    stream: ({params: ids}) =>
      this.#jsonApi
        .get<CommentMessages.AsProtobufJSON>('comments', {
          ids,
          limit: ids.length,
          skipPaginator: true,
          fields: {preview: true, route: true},
        })
        .pipe(map((response) => new Map(response.items?.map((message) => [message.id, message])))),
  });
  protected readonly comments = computed(() =>
    this.commentsResource.hasValue() ? this.commentsResource.value() : undefined,
  );

  readonly #resolving = computed(() => this.page()?.items.some((item) => item.resolving()) ?? false);
  protected readonly pictureId = form(signal(''), (path) => {
    required(path);
    validate(path, ({value}) => (validID(value().trim()) ? null : {kind: 'id'}));
    disabled(path, {when: ({state}) => state.submitting() || this.#resolving()});
  });
  protected readonly busy = computed(() => this.pictureId().submitting() || this.#resolving());
  #refreshPending = false;

  protected next(cursor: string) {
    if (!this.busy()) this.cursors.update((cursors) => [...cursors, cursor]);
  }

  protected previous() {
    if (!this.busy()) this.cursors.update((cursors) => cursors.slice(0, -1));
  }

  protected async resolve(item: Candidate) {
    const {id, foundTime} = item.candidate;
    if (
      item.resolving() ||
      item.resolved() ||
      !foundTime ||
      this.pictureId().submitting() ||
      this.candidatesResource.isLoading()
    )
      return;
    item.resolving.set(true);
    try {
      await firstValueFrom(this.#api.resolveCandidate(id, foundTime));
      item.resolved.set(true);
    } catch (error: unknown) {
      this.#refreshPending = true;
      this.#toasts.handleError(error);
    } finally {
      item.resolving.set(false);
      if (this.#refreshPending && !this.#resolving()) {
        this.#refreshPending = false;
        this.candidatesResource.reload();
      }
    }
  }

  protected add() {
    if (this.busy()) return;
    void submit(this.pictureId, async () => {
      try {
        await firstValueFrom(this.#api.addCandidate(this.objectionId(), this.pictureId().value().trim()));
        this.pictureId().reset('');
        this.cursors.set(['0']);
      } catch (error: unknown) {
        this.#toasts.handleError(error);
      }
    });
  }
}
