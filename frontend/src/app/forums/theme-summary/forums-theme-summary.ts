import type {OnInit, ResourceRef} from '@angular/core';
import type {Theme, User} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject, Injector, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {UserService} from '@services/user';
import {PastTimeIndicator} from '@utils/past-time-indicator/past-time-indicator';
import {timestampToDate} from '@utils/timestamp';
import {getForumsThemeDescriptionTranslation, getForumsThemeTranslation} from '@utils/translations';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-forums-theme-summary',
  imports: [RouterLink, PastTimeIndicator, UserLink],
  templateUrl: './forums-theme-summary.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsThemeSummary implements OnInit {
  readonly #userService = inject(UserService);
  readonly #injector = inject(Injector);

  // A required input isn't readable at construction time, so (like Comments) these
  // resources are built in ngOnInit() with an explicit injector rather than as field initializers.
  readonly theme = input.required<Theme>();

  protected lastMessageAuthorResource!: ResourceRef<null | undefined | User>;

  protected readonly lastTopicData = computed(() => this.theme().lastTopic);
  protected readonly lastMessageData = computed(() => this.lastTopicData()?.lastMessage);
  protected readonly lastMessageAuthorData = computed(() =>
    this.lastMessageAuthorResource.hasValue() ? this.lastMessageAuthorResource.value() : undefined,
  );

  protected readonly lastMessageDate = computed(() => timestampToDate(this.lastMessageData()?.createTime));

  ngOnInit(): void {
    this.lastMessageAuthorResource = rxResource({
      id: `forums-theme-summary-last-message-author-${this.theme().id}-${this.lastMessageData()?.authorId ?? ''}`,
      injector: this.#injector,
      params: () => this.lastMessageData()?.authorId,
      stream: ({params: authorId}) => this.#userService.getUser$(authorId),
    });
  }

  protected getForumsThemeTranslation(id: string): string {
    return getForumsThemeTranslation(id);
  }

  protected getForumsThemeDescriptionTranslation(id: string): string {
    return getForumsThemeDescriptionTranslation(id);
  }
}
