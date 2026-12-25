import type {User} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {RouterLink} from '@angular/router';
import {CommentsType, CommentsUnSubscribeRequest, Topic, UpdateTopicRequest} from '@grpc/spec.pb';
import {CommentsClient, ForumsClient} from '@grpc/spec.pbsc';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {PastTimeIndicator} from '@utils/past-time-indicator/past-time-indicator';
import {timestampToDate} from '@utils/timestamp';
import {hasGrpcStatus} from 'app/grpc';
import {ToastsService} from 'app/toasts/toasts.service';
import {UserLink} from 'app/user/user/user-link';
import {StatusCode} from 'grpc-web-client/statuscode';
import {firstValueFrom} from 'rxjs';

import type {TopicChange} from '../../topic-change';

@Component({
  // Attribute selector on tr, not an element selector - see the identical note on
  // CarsAttrsChangeLogRow in cars/attrs-change-log/row/cars-attrs-change-log-row.ts.
  // eslint-disable-next-line @angular-eslint/component-selector -- attribute selector needed on tr, see above
  selector: 'tr[app-forums-topic-list-item]',
  imports: [RouterLink, PastTimeIndicator, UserLink],
  templateUrl: './forums-topic-list-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsTopicListItem {
  readonly #comments = inject(CommentsClient);
  readonly #toastService = inject(ToastsService);
  readonly #grpc = inject(ForumsClient);
  readonly authors = input<Map<string, User>>();
  readonly topic = input.required<Topic>();
  readonly refreshing = input(false);
  readonly showSubscribe = input(false);
  readonly forumAdmin = input(false);

  protected readonly pending = signal(false);
  readonly stale = output();
  readonly #conflicted = signal<Topic | undefined>(undefined);
  protected readonly busy = computed(() => this.pending() || this.refreshing() || this.#conflicted() === this.topic());
  readonly changed = output<TopicChange>();
  protected readonly createdAt = computed(() => timestampToDate(this.topic().createTime));

  protected readonly lastMessageData = computed(() => this.topic().lastMessage);
  protected readonly lastMessageDate = computed(() => timestampToDate(this.lastMessageData()?.createTime));
  protected async change(action: 'closed' | 'deleted' | 'normal' | 'unsubscribe') {
    if (this.busy()) return;
    this.pending.set(true);
    const topic = this.topic();
    const id = topic.id;
    try {
      const request =
        action === 'unsubscribe'
          ? this.#comments.unSubscribe(
              new CommentsUnSubscribeRequest({itemId: id, typeId: CommentsType.FORUMS_TYPE_ID}),
            )
          : this.#grpc.updateTopic(
              new UpdateTopicRequest({
                expectedThemeId: topic.themeId,
                expectedStatus: topic.status,
                topic: new Topic({id, status: action}),
                updateMask: new FieldMask({paths: ['status']}),
              }),
            );
      await firstValueFrom(request);
      if (this.topic() === topic) this.changed.emit({topic, action});
    } catch (error) {
      if (hasGrpcStatus(error, StatusCode.ABORTED) && topic === this.topic()) {
        this.#conflicted.set(topic);
        this.stale.emit();
      }
      this.#toastService.handleError(error);
    } finally {
      this.pending.set(false);
    }
  }
}
