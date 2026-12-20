import type {OnInit} from '@angular/core';
import type {Item, Pages, Picture} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe, DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {NewboxRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {formatDate, formatGrpcDate, parseGrpcDate, parseStringToGrpcDate} from '@services/utils';
import {catchError, combineLatest, distinctUntilChanged, EMPTY, map, of, shareReplay, switchMap} from 'rxjs';

import {chunkBy} from '../chunk';
import {Paginator} from '../paginator/paginator/paginator';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';
import {ToastsService} from '../toasts/toasts.service';
import {NewListItem} from './list-item/new-list-item';

interface APINewGroupRepacked {
  chunks?: Picture[][];
  item?: Item | undefined;
  pictures?: Picture[] | undefined;
  totalPictures?: number;
  type: string;
}

interface Data {
  current: DayCount;
  groups: (APINewGroupRepacked | null)[];
  next: DayCount;
  paginator: Pages | undefined;
  prev: DayCount;
}

interface DayCount {
  count: number;
  date: Date | null;
}

@Component({
  selector: 'app-new',
  imports: [RouterLink, NewListItem, Paginator, AsyncPipe, DatePipe, Thumbnail],
  templateUrl: './new-pictures-page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NewPicturesPage implements OnInit {
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly #page$: Observable<number> = this.#route.queryParamMap.pipe(
    map((params) => Number.parseInt(params.get('page') ?? '', 10)),
    distinctUntilChanged(),
  );

  protected readonly date$: Observable<string> = this.#route.paramMap.pipe(
    map((params) => params.get('date') ?? ''),
    distinctUntilChanged(),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly data$: Observable<Data> = combineLatest([this.#page$, this.date$]).pipe(
    switchMap(([page, date]) =>
      this.#picturesClient
        .getNewbox(
          new NewboxRequest({
            date: parseStringToGrpcDate(date),
            language: this.#languageService.language,
            page,
          }),
        )
        .pipe(
          catchError((response: unknown) => {
            this.#toastService.handleError(response);
            return EMPTY;
          }),
          switchMap((response) => {
            const currentDateStr = response.currentDate ? formatGrpcDate(response.currentDate) : '';
            if (date !== currentDateStr) {
              void this.#router.navigate(['/new', currentDateStr]);
              return EMPTY;
            }
            return of(response);
          }),
        ),
    ),
    map((response) => ({
      current: {
        count: response.currentCount,
        date: response.currentDate ? parseGrpcDate(response.currentDate) : null,
      },
      groups: (response.groups ?? [])
        .filter((group) => group.type === 'item' || group.type === 'pictures')
        .map((group) => {
          let repackedGroup: APINewGroupRepacked | null = null;

          switch (group.type) {
            case 'item':
              repackedGroup = group;
              break;
            case 'pictures':
              repackedGroup = {
                chunks: chunkBy(group.pictures ?? [], 6),
                type: group.type,
              };
              break;
          }

          return repackedGroup;
        }),
      next: {
        count: response.nextCount,
        date: response.nextDate ? parseGrpcDate(response.nextDate) : null,
      },
      paginator: response.paginator,
      prev: {
        count: response.prevCount,
        date: response.prevDate ? parseGrpcDate(response.prevDate) : null,
      },
    })),
  );

  protected readonly formatDate = formatDate;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ITEM_NEW});
  }
}
