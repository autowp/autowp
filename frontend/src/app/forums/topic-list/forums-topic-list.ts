import type {Topic} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {AuthService, Role} from '@services/auth-service';

import type {TopicChange} from '../topic-change';

import {forumUsers} from '../forum-users';
import {ForumsTopicListItem} from './topic-list-item/forums-topic-list-item';
@Component({
  selector: 'app-forums-topic-list',
  imports: [ForumsTopicListItem],
  templateUrl: './forums-topic-list.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsTopicList {
  readonly #auth = inject(AuthService);

  readonly topics = input.required<Topic.AsProtobufJSON[]>();

  readonly refreshing = input(false);
  readonly showSubscribe = input(false);

  protected readonly authors = forumUsers(() =>
    this.topics().flatMap((topic) => [topic.userId, topic.lastMessage?.authorId]),
  );
  readonly stale = output();
  readonly changed = output<TopicChange>();

  protected readonly forumAdmin = this.#auth.hasRole(Role.FORUMS_MODER);
}
