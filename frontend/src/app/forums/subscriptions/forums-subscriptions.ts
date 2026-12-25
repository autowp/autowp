import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router} from '@angular/router';
import {ListTopicsRequest} from '@grpc/spec.pb';
import {ForumsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {tap} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {syncPage} from '../../paginator/sync-page';
import {applyTopicChange, type TopicChange} from '../topic-change';
import {ForumsTopicList} from '../topic-list/forums-topic-list';
@Component({
  selector: 'app-forums-subscriptions',
  imports: [ResourceStatus, ForumsTopicList, Paginator],
  templateUrl: './forums-subscriptions.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsSubscriptions implements OnInit {
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #auth = inject(AuthService);
  readonly #grpc = inject(ForumsClient);

  readonly #syncPage = syncPage();
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly dataResource = rxResource({
    params: () =>
      this.#auth.account() ? {page: this.page(), account: this.#auth.account(), roles: this.#auth.roles()} : undefined,
    stream: ({params: {page}}) =>
      this.#grpc.listTopics(new ListTopicsRequest({page, subscription: true, includeLastMessage: true})).pipe(
        tap((response) => {
          this.#syncPage(page, response.paginator?.current);
        }),
      ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FORUMS});
  }

  protected change(change: TopicChange) {
    const resource = this.dataResource;
    if (!resource.hasValue()) return;
    const data = resource.value();
    const updated = applyTopicChange(data, change);
    if (updated === data) return;

    if (
      !updated &&
      data.items?.length === 1 &&
      data.paginator &&
      data.paginator.current > 1 &&
      data.paginator.current === data.paginator.pageCount
    ) {
      void this.#router.navigate([], {
        relativeTo: this.#route,
        queryParams: {page: data.paginator.current - 1},
        queryParamsHandling: 'merge',
        replaceUrl: true,
      });
      return;
    }
    if (updated) resource.set(updated);
    else resource.reload();
  }
}
