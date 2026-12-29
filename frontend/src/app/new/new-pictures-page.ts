import type {OnInit} from '@angular/core';
import type {NewboxGroup, Pages, Picture} from '@grpc/models';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {NewboxRequest} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PictureDayNavigation, picturePage} from '@services/picture-day';
import {PicturesApi} from '@services/pictures-api';
import {calendarDateToDate, formatCalendarDate, formatDate, parseCalendarDate} from '@services/utils';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map, of} from 'rxjs';

import {chunkBy} from '../chunk';
import {Paginator} from '../paginator/paginator/paginator';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';
import {NewListItem} from './list-item/new-list-item';

type PictureGroup =
  (Pick<NewboxGroup, 'item' | 'pictures' | 'totalPictures'> & {type: 'item'}) | {chunks: Picture[][]; type: 'pictures'};

interface Data {
  current: DayCount;
  groups: PictureGroup[];
  next: DayCount;
  paginator: null | Pages;
  prev: DayCount;
}

interface DayCount {
  count: number;
  date: Date | null;
}

@Component({
  selector: 'app-new',
  imports: [ResourceStatus, RouterLink, NewListItem, Paginator, DatePipe, Thumbnail],
  templateUrl: './new-pictures-page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NewPicturesPage implements OnInit {
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #auth = inject(AuthService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);

  readonly #page = picturePage();
  protected readonly date = toSignal(this.#route.paramMap.pipe(map((params) => params.get('date') ?? '')), {
    requireSync: true,
  });

  protected readonly newboxResource = rxResource({
    id: `newbox-${this.date()}-${this.#page()}-${this.#auth.authenticated() ? 'auth' : 'anon'}`,
    params: () => authenticatedParams(this.#auth.authenticated(), {date: this.date(), page: this.#page()}),
    stream: ({params: {date, page, authenticated}}) => {
      const previous = PictureDayNavigation.take(this.#router, date);
      if (previous?.kind === 'new' && previous.page === page && previous.authenticated === authenticated)
        return of(previous.response);
      return this.#picturesApi.getNewbox(
        NewboxRequest.create({
          date: date ? parseCalendarDate(date) : undefined,
          language: this.#languageService.language,
          page,
        }),
      );
    },
  });

  protected readonly data = computed<Data | undefined>(() => {
    if (!this.newboxResource.hasValue()) return undefined;
    const response = this.newboxResource.value();
    if (!response.currentDate) return undefined;
    return {
      current: {
        count: response.currentCount,
        date: calendarDateToDate(response.currentDate),
      },
      groups: response.groups.flatMap((group): PictureGroup[] => {
        if (group.type === 'item') return [{...group, type: 'item'}];
        if (group.type === 'pictures') return [{type: 'pictures', chunks: chunkBy(group.pictures, 6)}];
        return [];
      }),
      next: {
        count: response.nextCount,
        date: response.nextDate ? calendarDateToDate(response.nextDate) : null,
      },
      paginator: response.paginator,
      prev: {
        count: response.prevCount,
        date: response.prevDate ? calendarDateToDate(response.prevDate) : null,
      },
    };
  });

  protected readonly formatDate = formatDate;

  constructor() {
    effect(() => {
      if (!this.newboxResource.hasValue()) return;
      const response = this.newboxResource.value();
      const authenticated = this.#auth.authenticated();
      if (authenticated === undefined || !response.currentDate) return;
      const current = formatCalendarDate(response.currentDate);
      if (current !== this.date()) {
        void this.#router.navigate(['/new', current], {
          replaceUrl: true,
          queryParamsHandling: 'preserve',
          info: new PictureDayNavigation({kind: 'new', response, page: this.#page(), authenticated}),
        });
      }
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ITEM_NEW});
  }
}
