import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {AttrConflictsRequest} from '@grpc/spec.pb';
import {AttrsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {getAttrsTranslation, getUnitAbbrTranslation} from '@utils/translations';
import {map} from 'rxjs';

import {APIAttrsService} from '../../api/attrs/attrs.service';
import {Paginator} from '../../paginator/paginator/paginator';
import {UserLink} from '../../user/user/user-link';

function mapFilter(filter: null | string): AttrConflictsRequest.Filter {
  switch (filter) {
    case '-1':
      return AttrConflictsRequest.Filter.I_DISAGREE;
    case '0':
      return AttrConflictsRequest.Filter.ALL;
    case '1':
      return AttrConflictsRequest.Filter.DO_NOT_AGREE_WITH_ME;
    case 'minus-weight':
      return AttrConflictsRequest.Filter.MINUS_WEIGHT;
  }

  return AttrConflictsRequest.Filter.ALL;
}

@Component({
  selector: 'app-account-specs-conflicts',
  imports: [ResourceStatus, RouterLink, UserLink, Paginator],
  templateUrl: './account-specs-conflicts.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountSpecsConflicts implements OnInit {
  readonly #languageService = inject(LanguageService);
  readonly #userService = inject(UserService);
  protected readonly auth = inject(AuthService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #attrsClient = inject(AttrsClient);
  readonly #attrsService = inject(APIAttrsService);

  protected readonly query = toSignal(
    this.#route.queryParamMap.pipe(
      map((params) => {
        return {
          page: pageNumber(params.getAll('page')),
          filter: mapFilter(params.get('filter')),
        };
      }),
    ),
    {
      requireSync: true,
      equal: (a, b) => a.page === b.page && a.filter === b.filter,
    },
  );

  protected readonly dataResource = rxResource({
    params: () => {
      const account = this.auth.account();
      return account ? {account, ...this.query()} : undefined;
    },
    stream: ({params: {page, filter}}) =>
      this.#attrsClient.getConflicts(
        new AttrConflictsRequest({
          filter,
          language: this.#languageService.language,
          page,
        }),
      ),
  });

  readonly #response = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));
  protected readonly attributesResource = rxResource({
    params: () => (this.#response()?.items?.length ? true : undefined),
    stream: () => this.#attrsService.attributesById$,
  });
  protected readonly authorsResource = rxResource({
    params: () => {
      const user = this.auth.user();
      if (!user) return undefined;
      const ids = this.#response()
        ?.items?.flatMap((conflict) => (conflict.values ?? []).map((value) => value.userId))
        .filter((id) => id !== '0' && id !== user.id);
      return ids?.length ? ids : undefined;
    },
    stream: ({params}) => this.#userService.getUserMap$(params),
  });
  protected readonly data = computed(() => {
    const user = this.auth.user();
    const data = this.#response();
    if (!user || !data) return undefined;
    const attributes = this.attributesResource.hasValue() ? this.attributesResource.value() : undefined;
    const authors = this.authorsResource.hasValue() ? this.authorsResource.value() : undefined;
    return {
      conflicts: (data.items ?? []).map((conflict) => {
        const attribute = attributes?.get(conflict.attributeId);
        const unit = attribute?.unitId;
        return {
          attribute,
          conflict,
          unitName: unit && unit !== '0' ? getUnitAbbrTranslation(unit) : null,
          values: (conflict.values ?? []).map((value) => ({
            own: user.id === value.userId,
            user: authors?.get(value.userId),
            value,
          })),
        };
      }),
      paginator: data.paginator,
    };
  });

  protected readonly AttrConflictsRequest = AttrConflictsRequest;

  protected getAttrsTranslation(id: string): string {
    return getAttrsTranslation(id);
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT_SPECS_CONFLICTS});
  }
}
