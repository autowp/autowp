import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink, RouterOutlet} from '@angular/router';
import {ForumsClient, PicturesClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {AuthService} from '@services/auth-service';
import {MessageService} from '@services/message';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {of} from 'rxjs';

interface SidebarItem {
  active?: boolean;
  count?: number | undefined;
  icon?: string;
  name: string;
  newCount?: number | undefined;
  pageId?: PageId;
  routerLink?: string[];
  routerLinkParams?: Record<string, string>;
}

@Component({
  selector: 'app-account',
  imports: [RouterLink, RouterOutlet, ResourceStatus],
  templateUrl: './account.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {'(window:focus)': 'pictureSummaryResource.reload()'},
})
export class Account {
  readonly #messageService = inject(MessageService);
  readonly #auth = inject(AuthService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #pageEnv = inject(PageEnvService);
  readonly #forumsClient = inject(ForumsClient);
  protected readonly userStatus = this.#auth.userStatus;

  protected readonly forumSummaryResource = rxResource({
    params: () => this.#auth.account(),
    stream: ({params}) => (params ? this.#forumsClient.getUserSummary(new Empty()) : of(null)),
  });
  protected readonly messageSummaryResource = this.#messageService.counts;
  protected readonly pictureSummaryResource = rxResource({
    params: () => this.#auth.account() ?? undefined,
    stream: () => this.#picturesClient.getUserSummary(new Empty()),
  });

  readonly #items = computed(() => {
    const user = this.#auth.user();
    if (!user) return [] as SidebarItem[];
    const forumSummary = this.forumSummaryResource.hasValue() ? this.forumSummaryResource.value() : undefined;
    const messageSummary = this.messageSummaryResource.hasValue()
      ? this.messageSummaryResource.value().summary
      : undefined;
    const picturesSummary = this.pictureSummaryResource.hasValue() ? this.pictureSummaryResource.value() : undefined;
    const items: SidebarItem[] = [
      {
        icon: 'bi-person',
        name: $localize`Profile`,
        pageId: PageId.ACCOUNT_PROFILE,
        routerLink: ['/account/profile'],
      },
      {
        icon: 'bi-person-lines-fill',
        name: $localize`Contacts`,
        pageId: PageId.ACCOUNT_CONTACTS,
        routerLink: ['/account/contacts'],
      },
      {
        icon: 'bi-slash-circle',
        name: $localize`Blacklist`,
        pageId: PageId.ACCOUNT_BLACKLIST,
        routerLink: ['/account/blacklist'],
      },
      {
        icon: 'bi-envelope-open',
        name: $localize`My e-mail`,
        pageId: PageId.ACCOUNT_EMAIL,
        routerLink: ['/account/email'],
      },
      {
        icon: 'bi-lock',
        name: $localize`Access Control`,
        pageId: PageId.ACCOUNT_ACCESS,
        routerLink: ['/account/access'],
      },
      {
        icon: 'bi-asterisk',
        name: $localize`My accounts`,
        pageId: PageId.ACCOUNT,
        routerLink: ['/account/accounts'],
      },
      {
        count: picturesSummary?.acceptedCount,
        icon: 'bi-grid-3x2-gap-fill',
        name: $localize`My pictures`,
        pageId: PageId.ACCOUNT_PICTURES,
        routerLink: ['/users', user.identity || 'user' + user.id, 'pictures'],
      },
      {
        count: picturesSummary?.inboxCount,
        icon: 'bi-grid-3x2-gap-fill',
        name: $localize`Unmoderated`,
        pageId: PageId.ACCOUNT_INBOX_PICTURES,
        routerLink: ['/account/inbox-pictures'],
      },
      {
        count: forumSummary ? forumSummary.subscriptionsCount : undefined,
        icon: 'bi-bookmark',
        name: $localize`Forums subscriptions`,
        pageId: PageId.FORUM_SUBSCRIPTIONS,
        routerLink: ['/forums/subscriptions'],
      },
      {
        name: $localize`Specifications`,
      },
      {
        icon: 'bi-exclamation-triangle',
        name: $localize`Conflicts`,
        pageId: PageId.ACCOUNT_SPECS_CONFLICTS,
        routerLink: ['/account/specs-conflicts'],
      },
      {
        name: $localize`Personal messages`,
      },
      {
        count: messageSummary ? messageSummary.inboxCount : undefined,
        icon: 'bi-chat-text',
        name: $localize`Inbox`,
        newCount: messageSummary ? messageSummary.inboxNewCount : undefined,
        pageId: PageId.ACCOUNT_MESSAGES,
        routerLink: ['/account/messages'],
      },
      {
        count: messageSummary ? messageSummary.sentCount : undefined,
        icon: 'bi-chat-text',
        name: $localize`Sent`,
        pageId: PageId.ACCOUNT_MESSAGES_SENT,
        routerLink: ['/account/messages'],
        routerLinkParams: {folder: 'sent'},
      },
      {
        count: messageSummary ? messageSummary.systemCount : undefined,
        icon: 'bi-chat-text',
        name: $localize`System messages`,
        newCount: messageSummary ? messageSummary.systemNewCount : undefined,
        pageId: PageId.ACCOUNT_MESSAGES_SYSTEM,
        routerLink: ['/account/messages'],
        routerLinkParams: {folder: 'system'},
      },
    ];

    return items;
  });

  protected readonly items = computed(() =>
    this.#items().map((item) => (item.pageId ? {...item, active: this.#pageEnv.isActive(item.pageId)} : item)),
  );
}
