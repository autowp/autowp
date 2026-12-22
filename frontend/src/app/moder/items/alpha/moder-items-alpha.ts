import type {OnInit} from '@angular/core';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemList, ItemListOptions, ItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {combineLatest, map, of, shareReplay, switchMap} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';

@Component({
  selector: 'app-moder-items-alpha',
  imports: [RouterLink, Paginator, AsyncPipe],
  templateUrl: './moder-items-alpha.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsAlpha implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly groups$ = this.#itemsClient.getAlpha(new Empty());

  protected readonly char$ = this.#route.queryParamMap.pipe(
    map((query) => query.get('char')),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  readonly #page$ = this.#route.queryParamMap.pipe(map((query) => Number.parseInt(query.get('page') ?? '', 10)));

  protected readonly items$ = combineLatest([this.char$, this.#page$]).pipe(
    switchMap(([char, page]) =>
      char
        ? this.#itemsClient.list(
            new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
              language: this.#languageService.language,
              limit: 40,
              options: new ItemListOptions({nameFirstChar: char, nameFirstCharAnyLanguage: true}),
              page,
            }),
          )
        : of(new ItemList()),
    ),
  );

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_ITEMS_ALPHA,
    });
  }
}
