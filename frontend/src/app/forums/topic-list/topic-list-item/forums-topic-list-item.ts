import type {Topic, User} from '@grpc/spec.pb';

import {HttpErrorResponse, HttpStatusCode} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {RouterLink} from '@angular/router';
import {CommentsType} from '@grpc/spec.pb';
import {PastTimeIndicator} from '@utils/past-time-indicator/past-time-indicator';
import {CommentsApi} from 'app/comments/comments-api';
import {ForumsApi} from 'app/forums/forums-api';
import {ToastsService} from 'app/toasts/toasts.service';
import {UserLink} from 'app/user/user/user-link';
import {firstValueFrom} from 'rxjs';

import type {TopicChange} from '../../topic-change';

const httpConflict: number = HttpStatusCode.Conflict;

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
  readonly #comments = inject(CommentsApi);
  readonly #toastService = inject(ToastsService);
  readonly #forumsApi = inject(ForumsApi);
  readonly authors = input<Map<string, User.AsProtobufJSON>>();
  readonly topic = input.required<Topic.AsProtobufJSON>();
  readonly refreshing = input(false);
  readonly showSubscribe = input(false);
  readonly forumAdmin = input(false);

  protected readonly pending = signal(false);
  readonly stale = output();
  readonly #conflicted = signal<Topic.AsProtobufJSON | undefined>(undefined);
  protected readonly busy = computed(() => this.pending() || this.refreshing() || this.#conflicted() === this.topic());
  readonly changed = output<TopicChange>();
  protected readonly createdAt = computed(() => this.topic().createTime);

  protected readonly lastMessageData = computed(() => this.topic().lastMessage);
  protected readonly lastMessageDate = computed(() => this.lastMessageData()?.createTime);
  protected async change(action: 'closed' | 'deleted' | 'normal' | 'unsubscribe') {
    if (this.busy()) return;
    this.pending.set(true);
    const topic = this.topic();
    const id = topic.id;
    try {
      const request =
        action === 'unsubscribe'
          ? this.#comments.setSubscription(CommentsType.FORUMS_TYPE_ID, id, false)
          : this.#forumsApi.updateTopic(topic, {status: action});
      await firstValueFrom<unknown>(request);
      if (this.topic() === topic) this.changed.emit({topic, action});
    } catch (error) {
      if (error instanceof HttpErrorResponse && error.status === httpConflict && topic === this.topic()) {
        this.#conflicted.set(topic);
        this.stale.emit();
      }
      this.#toastService.handleError(error);
    } finally {
      this.pending.set(false);
    }
  }
}
