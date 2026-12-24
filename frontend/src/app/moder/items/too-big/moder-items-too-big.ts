import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {ItemFields, ItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map} from 'rxjs';

@Component({
  selector: 'app-moder-items-too-big',
  imports: [RouterLink, ResourceStatus],
  templateUrl: './moder-items-too-big.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsTooBig implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly items = rxResource({
    stream: () =>
      this.#itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({childsCount: true, nameHtml: true}),
            language: this.#languageService.language,
            limit: 100,
            skipPaginator: true,
            order: ItemsRequest.Order.CHILDS_COUNT,
          }),
        )
        .pipe(map((response) => response.items ?? [])),
  });

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_ITEMS,
    });
  }
}
