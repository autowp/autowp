import type {OnInit} from '@angular/core';
import type {DfDistance, Item, Picture, PicturesList} from '@grpc/models';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, inject, input, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  DfDistanceFields,
  DfDistanceListOptions,
  DfDistanceRequest,
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PictureActionsApi} from '@services/picture-actions-api';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {Paginator} from 'app/paginator/paginator/paginator';
import {Thumbnail} from 'app/thumbnail/thumbnail/thumbnail';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, debounceTime, EMPTY, firstValueFrom, map, of, switchMap} from 'rxjs';

const nonRemovingStatuses = [PictureStatus.PICTURE_STATUS_ACCEPTED, PictureStatus.PICTURE_STATUS_INBOX];

const similarPictureFields = () =>
  PictureFields.create({
    nameHtml: true,
    replaceable: PicturesRequest.create({fields: PictureFields.create({thumbMedium: true})}),
    thumbMedium: true,
  });

const unresolvedSimilarPictureListOptions = () =>
  PictureListOptions.create({
    dfDistance: DfDistanceListOptions.create({dstPicture: PictureListOptions.create({statuses: nonRemovingStatuses})}),
    statuses: nonRemovingStatuses,
  });

@Component({
  selector: 'app-moder-pictures-similar',
  imports: [ResourceStatus, Paginator, RouterLink, Thumbnail, NgbTypeahead, FormField],
  templateUrl: './moder-pictures-similar.html',
  styleUrl: './moder-pictures-similar.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesSimilar implements OnInit {
  readonly #language = inject(LanguageService);
  readonly #route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #pictureActions = inject(PictureActionsApi);
  readonly #picturesApi = inject(PicturesApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #toastService = inject(ToastsService);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly brandID = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('brand_id') ?? '')), {
    requireSync: true,
  });

  protected readonly brandQuery = form(signal(''));

  readonly #pending = signal(new Set<string>());
  readonly #revision = signal(0);
  #refreshNeeded = false;
  #cache = new Map<string, Picture>();
  #cachePage = '';

  protected readonly brandsDataSource: (text$: Observable<string>) => Observable<Item[]> = (
    text$: Observable<string>,
  ) =>
    text$.pipe(
      debounceTime(200),
      switchMap((query) => {
        if (query === '') {
          return of([]);
        }

        return this.#itemsApi
          .list(
            ItemsRequest.create({
              fields: ItemFields.create({nameHtml: true, nameText: true}),
              language: this.#language.language,
              limit: 10,
              options: ItemListOptions.create({
                autocomplete: query,
                descendant: ItemParentCacheListOptions.create({
                  pictureItemsByItemId: PictureItemListOptions.create({
                    pictures: unresolvedSimilarPictureListOptions(),
                  }),
                }),
                typeId: ItemType.ITEM_TYPE_BRAND,
              }),
            }),
          )
          .pipe(
            catchError((err: unknown) => {
              this.#toastService.handleError(err);
              return EMPTY;
            }),
            map((response) => response.items),
          );
      }),
    );

  protected readonly picturesResource = rxResource({
    id: `moder-pictures-similar-${this.brandID()}-${this.page()}`,
    params: () => ({brandID: this.brandID(), page: this.page(), revision: this.#revision()}),
    stream: ({params: {brandID, page}}) => {
      const key = `${brandID}:${page}`;
      const reuse = key === this.#cachePage && this.#cache.size > 0;
      const options = unresolvedSimilarPictureListOptions();
      if (brandID)
        options.pictureItem = PictureItemListOptions.create({
          itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: brandID}),
        });
      const fields = reuse ? PictureFields.create() : similarPictureFields();
      fields.dfDistance = DfDistanceRequest.create({
        options: options.dfDistance,
        fields: reuse
          ? undefined
          : DfDistanceFields.create({dstPicture: PicturesRequest.create({fields: similarPictureFields()})}),
        limit: 5,
      });
      return this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields,
            options,
            language: this.#language.language,
            limit: 12,
            order: PicturesRequest.Order.ORDER_DF_DISTANCE_SIMILARITY,
            page,
            paginator: true,
          }),
        )
        .pipe(switchMap((response) => this.resolvePictures(response, key, reuse)));
    },
  });
  protected readonly data = computed(() =>
    this.picturesResource.hasValue() ? this.picturesResource.value() : undefined,
  );

  // Recheck order, pagination and the five nearest neighbours after a decision.
  // Keep only this page's thumbnails and fetch newly visible IDs together.
  private resolvePictures(response: PicturesList, key: string, reuse: boolean) {
    const rows = response.items;
    const ids = new Set<string>();
    const details = new Map<string, Picture>();
    for (const row of rows) {
      ids.add(row.id);
      if (!reuse) details.set(row.id, row);
      for (const match of row.dfDistances?.items ?? []) {
        ids.add(match.dstPictureId);
        if (match.dstPicture) details.set(match.dstPictureId, match.dstPicture);
      }
    }
    for (const id of ids) {
      const cached = reuse ? this.#cache.get(id) : undefined;
      if (cached) details.set(id, cached);
    }
    const missing = [...ids].filter((id) => !details.has(id));
    const extra = missing.length
      ? this.#picturesApi
          .getPictures(
            PicturesRequest.create({
              options: PictureListOptions.create({ids: missing, statuses: nonRemovingStatuses}),
              fields: similarPictureFields(),
              language: this.#language.language,
              limit: missing.length,
            }),
          )
          .pipe(map((result) => result.items))
      : of([]);
    return extra.pipe(
      map((items) => {
        for (const item of items) details.set(item.id, item);
        this.#cache = details;
        this.#cachePage = key;
        const pictures = this.visibleMatches(rows, details);
        return {pictures, paginator: response.paginator};
      }),
    );
  }

  private visibleMatches(rows: Picture[], details: Map<string, Picture>) {
    return rows.flatMap((row) => {
      const picture = details.get(row.id);
      const matches = (row.dfDistances?.items ?? []).flatMap((match) => {
        const destination = details.get(match.dstPictureId);
        return destination ? [{match, destination}] : [];
      });
      return picture && matches.length ? [{picture, matches}] : [];
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURES_SIMILAR,
      title: $localize`Similar pictures`,
    });

    if (this.brandID() && !this.brandQuery().value()) {
      this.brandQuery().value.set('#' + this.brandID());
    }
  }

  protected brandFormatter(x: Item | string) {
    return typeof x === 'string' ? x : x.nameText;
  }

  protected brandOnSelect(e: NgbTypeaheadSelectItemEvent<Item>): void {
    e.preventDefault();
    this.brandQuery().value.set(e.item.nameText);
    void this.#router.navigate([], {
      queryParams: {brand_id: e.item.id, page: null},
      queryParamsHandling: 'merge',
    });
  }

  protected clearBrand(): void {
    this.brandQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {brand_id: null, page: null},
      queryParamsHandling: 'merge',
    });
  }

  private pairKey(id: string, other: string): string {
    return id < other ? `${id}-${other}` : `${other}-${id}`;
  }

  protected pending(id: string, other: string): boolean {
    return this.#pending().has(this.pairKey(id, other));
  }

  protected async hideSimilar(picture: Picture, match: DfDistance): Promise<void> {
    const key = this.pairKey(picture.id, match.dstPictureId);
    if (this.#pending().has(key)) return;
    this.#pending.update((keys) => new Set(keys).add(key));
    try {
      await firstValueFrom(this.#pictureActions.deleteSimilar(picture.id, match.dstPictureId));
      this.#refreshNeeded = true;
      const data = this.data();
      if (data) {
        const pictures = data.pictures
          .map((row) => ({
            ...row,
            matches: row.matches.filter((item) => this.pairKey(row.picture.id, item.destination.id) !== key),
          }))
          .filter((row) => row.matches.length > 0);
        this.picturesResource.set({...data, pictures});
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      const remaining = new Set(this.#pending());
      remaining.delete(key);
      this.#pending.set(remaining);
      if (!remaining.size && this.#refreshNeeded) {
        this.#refreshNeeded = false;
        if (!this.picturesResource.reload()) this.#revision.update((value) => value + 1);
      }
    }
  }
}
