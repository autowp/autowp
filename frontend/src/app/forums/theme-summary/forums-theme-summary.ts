import type {Theme, User} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';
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
export class ForumsThemeSummary {
  readonly author = input<User>();
  readonly theme = input.required<Theme>();

  protected readonly lastTopicData = computed(() => this.theme().lastTopic);
  protected readonly lastMessageData = computed(() => this.lastTopicData()?.lastMessage);
  protected readonly lastMessageDate = computed(() => timestampToDate(this.lastMessageData()?.createTime));

  protected getForumsThemeTranslation(id: string): string {
    return getForumsThemeTranslation(id);
  }

  protected getForumsThemeDescriptionTranslation(id: string): string {
    return getForumsThemeDescriptionTranslation(id);
  }
}
