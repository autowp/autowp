import type {OnInit, ResourceRef} from '@angular/core';
import type {Item, ItemLink, PictureItem, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {DatePipe, DecimalPipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  inject,
  Injector,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {
  CommentsSubscribeRequest,
  CommentsType,
  CommentsUnSubscribeRequest,
  ContentReportEntityType,
  ItemFields,
  ItemLinkListOptions,
  ItemLinksRequest,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemParentListOptions,
  ItemsRequest,
  ItemType,
  Picture,
  PictureItemFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PictureLicense,
  PictureStatus,
  PicturesVoteRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {CommentsClient, ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {
  NgbDropdown,
  NgbDropdownMenu,
  NgbDropdownToggle,
  NgbModal,
  NgbProgressbar,
  NgbTooltip,
} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {UserService} from '@services/user';
import {browserWindow} from '@utils/browser-window';
import {LicenseBadge, pictureLicenseOptions} from '@utils/license-badge/license-badge';
import {LicenseHelpModal} from '@utils/license-help-modal/license-help-modal';
import {maxCodePoints} from '@utils/max-code-points';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {getPictureLicenseTranslation, pictureLicenseRequiresSourceUrl} from '@utils/translations';
import {NgDatePipesModule, NgMathPipesModule} from 'ngx-pipes';
import {RemarkModule} from 'ngx-remark';
import {catchError, EMPTY, finalize, firstValueFrom, map, of} from 'rxjs';

import {ModerPicturesPerspectivePicker} from '../moder/pictures/perspective-picker/moder-pictures-perspective-picker';
import {PictureModerVote} from '../picture-moder-vote/picture-moder-vote/picture-moder-vote';
import {ReportButton} from '../report/report-button';
import {Share} from '../share/share';
import {ToastsService} from '../toasts/toasts.service';
import {UserLink} from '../user/user/user-link';
import {PicturePaginator} from './picture-paginator';
@Component({
  selector: 'app-picture',
  imports: [
    RouterLink,
    Share,
    UserLink,
    NgbTooltip,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    NgbProgressbar,
    ModerPicturesPerspectivePicker,
    DecimalPipe,
    DatePipe,
    NgMathPipesModule,
    NgDatePipesModule,
    TimeAgoPipe,
    PicturePaginator,
    PictureModerVote,
    ReportButton,
    RemarkModule,
    LicenseBadge,
    FormField,
  ],
  templateUrl: './picture-details.html',
  styleUrl: './picture-details.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PictureDetails implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #router = inject(Router);
  readonly #commentsGrpc = inject(CommentsClient);
  readonly #userService = inject(UserService);
  readonly #toastService = inject(ToastsService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #cdr = inject(ChangeDetectorRef);
  readonly #injector = inject(Injector);
  readonly #modalService = inject(NgbModal);
  readonly #window = browserWindow();

  readonly prefix = input.required<string[]>();
  readonly galleryRoute = input.required<string[]>();
  readonly h2 = input(false);
  readonly changed = output<boolean>();

  protected readonly voting = signal(false);
  readonly picture = input.required<Picture>();

  // Uses timestampToDate() rather than picture().createTime?.toDate() directly in the template:
  // after this component is recreated from a TransferState-seeded resource on hydration (see the
  // ngOnInit() note below), `picture()` is a plain JSON-shaped object, not a real Picture class
  // instance, so createTime has no .toDate() method even though it still has seconds/nanos.
  protected readonly createdDate = computed(() => timestampToDate(this.picture().createTime));

  protected readonly osmURL = computed(() => {
    const point = this.picture().point;
    if (!point) {
      return null;
    }

    return (
      'https://www.openstreetmap.org/?mlat=' +
      point.latitude +
      '&mlon=' +
      point.longitude +
      '#map=6/' +
      point.latitude +
      '/' +
      point.longitude
    );
  });

  // Every resource below is chained off the `picture` input signal directly (not a raw Observable
  // stored on an object and subscribed lazily by the template via `| async`, the previous shape
  // here) — that pattern races Angular's SSR whenStable() check the same way the Articles list
  // author lookup did. resource() registers its pending task through Angular's reactive graph (an
  // effect scheduled at construction) instead, so it doesn't race.
  //
  // All of them are constructed in ngOnInit() (with an explicit injector, since ngOnInit isn't an
  // injection context), not as field initializers: `picture` is a *required* input, and Angular's
  // compiler forbids reading a required input's value before the class is fully constructed - it
  // isn't bound yet at field-initializer/constructor time. ngOnInit runs after Angular has bound
  // inputs, so `picture()` is safe to read there for the one-time `id` string.
  //
  // Every `id` is suffixed with `picture().id`. This component is recreated whenever its host
  // re-renders the `@else if (pictureResource.value(); as picture)` block it sits behind (e.g.
  // PicturePage) for a *different* picture - a static id would let that new instance
  // match a still-present TransferState entry from the previous picture (while Angular's
  // whenStable() hasn't resolved yet) and seed itself with the wrong picture's data.
  protected ownerResource!: ResourceRef<null | undefined | User>;
  protected moderVoteUsersResource!: ResourceRef<Record<string, User> | undefined>;

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that. None of the resources on this component have an inline error slot in the
  // template, so a transient error just leaves that section empty instead of throwing.
  protected readonly ownerData = computed(() =>
    this.ownerResource.hasValue() ? this.ownerResource.value() : undefined,
  );

  protected readonly moderVotes = computed(() => {
    const usersById = (this.moderVoteUsersResource.hasValue() ? this.moderVoteUsersResource.value() : undefined) ?? {};

    return (this.picture().pictureModerVotes?.items ?? []).map((vote) => ({
      reason: vote.reason,
      user: usersById[vote.userId] ?? null,
      vote: vote.vote,
    }));
  });

  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  protected readonly authenticated = this.#auth.authenticated;
  protected readonly showShareDialog = signal(false);
  protected readonly location = this.#window?.location;
  protected readonly statusLoading = signal(false);

  protected readonly currentUser = this.#auth.user;
  protected readonly isOwner = computed(() => {
    const uid = this.currentUser()?.id;
    const p = this.picture();

    return !!uid && uid !== '0' && uid === p.ownerId && p.status === PictureStatus.PICTURE_STATUS_ACCEPTED;
  });

  protected readonly licenseOptions: {label: string; value: PictureLicense}[] = pictureLicenseOptions.map((value) => ({
    label: getPictureLicenseTranslation(value.toString()),
    value,
  }));
  readonly #fillModel = linkedSignal({
    source: this.picture,
    computation: (picture, previous): {license: string; sourceUrl: string} =>
      previous?.source.id === picture.id && previous.source.sourceUrl === picture.sourceUrl
        ? previous.value
        : {license: String(PictureLicense.PICTURE_LICENSE_ALL_RIGHTS_RESERVED), sourceUrl: picture.sourceUrl},
  });
  protected readonly fillForm = form(this.#fillModel, (path) => {
    maxCodePoints(path.sourceUrl, 500);
    disabled(path, {when: ({state}) => state.submitting()});
  });
  protected readonly fillLicense = computed(() =>
    numericEnumValue(PictureLicense, Number(this.#fillModel().license), PictureLicense.PICTURE_LICENSE_UNKNOWN),
  );
  protected readonly fillSourceUrl = computed(() => this.#fillModel().sourceUrl);

  protected factoriesResource!: ResourceRef<Item[] | undefined>;
  protected categoriesResource!: ResourceRef<Item[] | undefined>;
  protected twinsResource!: ResourceRef<Item[] | undefined>;
  protected brandsResource!: ResourceRef<Item[] | undefined>;
  protected pictureItemsResource!: ResourceRef<PictureItem[] | undefined>;

  // Same reasoning as ownerData above.
  protected readonly factoriesData = computed(() =>
    this.factoriesResource.hasValue() ? this.factoriesResource.value() : undefined,
  );
  protected readonly categoriesData = computed(() =>
    this.categoriesResource.hasValue() ? this.categoriesResource.value() : undefined,
  );
  protected readonly twinsData = computed(() =>
    this.twinsResource.hasValue() ? this.twinsResource.value() : undefined,
  );
  protected readonly pictureItemsData = computed(() =>
    this.pictureItemsResource.hasValue() ? this.pictureItemsResource.value() : undefined,
  );

  protected readonly editableItems = computed(() => {
    const items = new Map<string, {depth: number; id: string; nameHtml: string}>();
    const brands = new Map<string, {id: string; nameHtml: string}>();
    for (const {item, itemId} of this.pictureItemsData() ?? []) {
      if (item?.itemTypeId === ItemType.ITEM_TYPE_BRAND) {
        brands.set(itemId, item);
      } else {
        items.set(itemId, {id: itemId, nameHtml: item?.nameHtml ?? '', depth: item?.route.length ?? 0});
      }
    }
    if (this.brandsResource.hasValue()) {
      for (const brand of this.brandsResource.value()) {
        items.delete(brand.id);
        brands.set(brand.id, brand);
      }
    }
    return [...Array.from(items.values()).sort((a, b) => b.depth - a.depth), ...brands.values()];
  });

  protected readonly contentItems = computed(() =>
    (this.pictureItemsData() ?? []).filter((item) => item.type === PictureItemType.PICTURE_ITEM_CONTENT),
  );

  protected readonly hasAuthorCredit = computed(() =>
    (this.pictureItemsData() ?? []).some((item) => item.type === PictureItemType.PICTURE_ITEM_AUTHOR),
  );

  protected linksResource!: ResourceRef<ItemLink[] | undefined>;

  // Same reasoning as ownerData above.
  protected readonly linksData = computed(() =>
    this.linksResource.hasValue() ? this.linksResource.value() : undefined,
  );

  protected readonly takenDate = computed<null | {date: Date; format: string}>(() => {
    const date = this.picture().takenDate;
    if (!date) {
      return null;
    }

    if (date.year) {
      const resDate = new Date();
      resDate.setFullYear(date.year, 0, 1);
      let format = 'yyyy';
      if (date.month) {
        resDate.setFullYear(date.year, date.month - 1, 1);
        format = 'MM.yyyy';
        if (date.day) {
          resDate.setFullYear(date.year, date.month - 1, date.day);
          format = 'dd.MM.yyyy';
        }
      }
      return {date: resDate, format};
    }

    return null;
  });

  protected readonly PictureItemType = PictureItemType;
  protected readonly PictureStatus = PictureStatus;
  protected readonly ContentReportEntityType = ContentReportEntityType;
  protected readonly ItemType = ItemType;
  protected readonly specsItemTypes = new Set([
    ItemType.ITEM_TYPE_CATEGORY,
    ItemType.ITEM_TYPE_ENGINE,
    ItemType.ITEM_TYPE_TWINS,
    ItemType.ITEM_TYPE_VEHICLE,
  ]);

  ngOnInit(): void {
    const pictureId = this.picture().id;

    this.ownerResource = rxResource({
      id: `picture-owner-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().ownerId,
      stream: ({params: ownerId}) => this.#userService.getUser$(ownerId),
    });

    this.moderVoteUsersResource = rxResource({
      id: `picture-moder-vote-users-${pictureId}`,
      injector: this.#injector,
      // A comma-joined string rather than the id array: a resource compares params by identity,
      // and a fresh array every recomputation makes it restart on hydration - throwing away the
      // value that arrived over TransferState and blanking every author on the page until the
      // refetch lands (or for good, if it comes back empty).
      params: () => [...new Set((this.picture().pictureModerVotes?.items ?? []).map((vote) => vote.userId))].join(','),
      // A plain object rather than a Map: TransferState round-trips resource values through
      // JSON.stringify/JSON.parse for hydration, and Map instances serialize to '{}' (no own
      // enumerable properties, no toJSON), losing all entries.
      stream: ({params: userIds}): Observable<Record<string, User>> => {
        if (userIds.length === 0) {
          return of({});
        }
        return this.#userService.getUserMap$(userIds.split(',')).pipe(
          map((userMap) => Object.fromEntries(userMap)),
          // getUserMap$ leaves out users the backend doesn't return (deleted or anonymous), so
          // this only catches a genuine RPC failure - degrade to showing no user rather than
          // erroring the whole resource over it.
          catchError(() => of({})),
        );
      },
    });

    this.factoriesResource = rxResource({
      id: `picture-factories-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}) =>
        this.#itemsClient
          .list(
            new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
              language: this.#languageService.language,
              limit: 10,
              options: new ItemListOptions({
                descendant: new ItemParentCacheListOptions({
                  pictureItemsByItemId: new PictureItemListOptions({pictureId}),
                }),
                typeId: ItemType.ITEM_TYPE_FACTORY,
              }),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });

    this.categoriesResource = rxResource({
      id: `picture-categories-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}) =>
        this.#itemsClient
          .list(
            new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
              language: this.#languageService.language,
              limit: 10,
              options: new ItemListOptions({
                child: new ItemParentListOptions({
                  item: new ItemListOptions({
                    typeIds: [ItemType.ITEM_TYPE_VEHICLE, ItemType.ITEM_TYPE_ENGINE],
                  }),
                  itemParentCacheItemByChild: new ItemParentCacheListOptions({
                    pictureItemsByItemId: new PictureItemListOptions({pictureId}),
                  }),
                }),
                typeId: ItemType.ITEM_TYPE_CATEGORY,
              }),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });

    this.twinsResource = rxResource({
      id: `picture-twins-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}) =>
        this.#itemsClient
          .list(
            new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
              language: this.#languageService.language,
              limit: 10,
              options: new ItemListOptions({
                descendant: new ItemParentCacheListOptions({
                  pictureItemsByItemId: new PictureItemListOptions({pictureId}),
                }),
                typeId: ItemType.ITEM_TYPE_TWINS,
              }),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });

    this.brandsResource = rxResource({
      id: `picture-brands-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}): Observable<Item[]> =>
        this.#itemsClient
          .list(
            new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
              language: this.#languageService.language,
              limit: 10,
              options: new ItemListOptions({
                descendant: new ItemParentCacheListOptions({
                  pictureItemsByItemId: new PictureItemListOptions({pictureId}),
                }),
                typeId: ItemType.ITEM_TYPE_BRAND,
              }),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });

    this.pictureItemsResource = rxResource({
      id: `picture-items-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}): Observable<PictureItem[]> =>
        this.#picturesClient
          .getPictureItems(
            new PictureItemsRequest({
              fields: new PictureItemFields({
                item: new ItemsRequest({
                  fields: new ItemFields({
                    altNames: true,
                    description: true,
                    design: true,
                    hasSpecs: true,
                    hasText: true,
                    nameHtml: true,
                    route: true,
                    specsRoute: true,
                  }),
                }),
              }),
              language: this.#languageService.language,
              options: new PictureItemListOptions({pictureId}),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });

    this.linksResource = rxResource({
      id: `picture-links-${pictureId}`,
      injector: this.#injector,
      params: () => this.picture().id,
      stream: ({params: pictureId}): Observable<ItemLink[]> =>
        this.#itemsClient
          .getItemLinks(
            new ItemLinksRequest({
              options: new ItemLinkListOptions({
                itemParentCacheDescendant: new ItemParentCacheListOptions({
                  pictureItemsByItemId: new PictureItemListOptions({pictureId}),
                }),
                type: 'official',
              }),
            }),
          )
          .pipe(map((response) => response.items ?? [])),
    });
  }

  protected pictureVoted() {
    this.changed.emit(true);
  }

  protected toggleShareDialog(): false {
    this.showShareDialog.set(!this.showShareDialog());
    return false;
  }

  protected setSubscribed(picture: Picture, value: boolean) {
    (value
      ? this.#commentsGrpc.subscribe(
          new CommentsSubscribeRequest({
            itemId: picture.id,
            typeId: CommentsType.PICTURES_TYPE_ID,
          }),
        )
      : this.#commentsGrpc.unSubscribe(
          new CommentsUnSubscribeRequest({
            itemId: picture.id,
            typeId: CommentsType.PICTURES_TYPE_ID,
          }),
        )
    )
      .pipe(
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe(() => {
        picture.subscribed = value;
        this.#cdr.markForCheck();
      });
  }

  protected vote(picture: Picture, value: number) {
    if (this.voting()) return;
    this.voting.set(true);
    this.#picturesClient
      .vote(
        new PicturesVoteRequest({
          pictureId: picture.id,
          value,
        }),
      )
      .pipe(
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          return EMPTY;
        }),
        finalize(() => {
          this.voting.set(false);
        }),
      )
      .subscribe((votes) => {
        picture.votes = votes;
        this.#cdr.markForCheck();
      });
  }

  protected openSource(picture: Picture) {
    if (picture.image && this.#window) {
      this.#window.open(picture.image.src);
    }
  }

  protected openGallery(picture: Picture, $event: MouseEvent) {
    if ($event.ctrlKey) {
      this.openSource(picture);
      return;
    }
    void this.#router.navigate(this.galleryRoute());
  }

  private setPictureStatus(picture: Picture, status: PictureStatus) {
    if (this.statusLoading()) return;
    this.statusLoading.set(true);
    this.#picturesClient
      .updatePicture(
        new UpdatePictureRequest({
          picture: new Picture({id: picture.id, status}),
          updateMask: new FieldMask({paths: ['status']}),
        }),
      )
      .pipe(
        catchError((err: unknown) => {
          this.#toastService.handleError(err);
          return EMPTY;
        }),
        // finalize, not the subscribe `complete` callback: on an error catchError swaps in EMPTY,
        // and the spinner must clear on that path too (and on unsubscribe).
        finalize(() => {
          this.statusLoading.set(false);
        }),
      )
      .subscribe(() => {
        this.changed.emit(true);
      });
  }

  protected unacceptPicture(picture: Picture) {
    this.setPictureStatus(picture, PictureStatus.PICTURE_STATUS_INBOX);
  }

  protected acceptPicture(picture: Picture) {
    this.setPictureStatus(picture, PictureStatus.PICTURE_STATUS_ACCEPTED);
  }

  protected deletePicture(picture: Picture) {
    this.setPictureStatus(picture, PictureStatus.PICTURE_STATUS_REMOVING);
  }

  protected restorePicture(picture: Picture) {
    this.setPictureStatus(picture, PictureStatus.PICTURE_STATUS_INBOX);
  }

  protected licenseNeedsSource(license: PictureLicense, sourceUrl: string): boolean {
    return pictureLicenseRequiresSourceUrl(license.toString()) && sourceUrl.trim() === '';
  }

  protected showLicenseHelp(): void {
    this.#modalService.open(LicenseHelpModal, {centered: true, size: 'lg'});
  }

  protected saveFillLicense(picture: Picture): void {
    const license = this.fillLicense();
    const sourceUrl = this.fillSourceUrl();
    if (this.licenseNeedsSource(license, sourceUrl)) return;
    void submit(this.fillForm, async () => {
      try {
        await firstValueFrom(
          this.#picturesClient.updatePicture(
            new UpdatePictureRequest({
              picture: new Picture({id: picture.id, license, sourceUrl}),
              updateMask: new FieldMask({
                paths: sourceUrl === picture.sourceUrl ? ['license'] : ['license', 'source_url'],
              }),
            }),
          ),
        );
        picture.license = license;
        picture.sourceUrl = sourceUrl;
        this.#cdr.markForCheck();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }

  protected saveFillSourceUrl(picture: Picture): void {
    const sourceUrl = this.fillSourceUrl();

    void submit(this.fillForm, async () => {
      try {
        await firstValueFrom(
          this.#picturesClient.updatePicture(
            new UpdatePictureRequest({
              picture: new Picture({id: picture.id, sourceUrl}),
              updateMask: new FieldMask({paths: ['source_url']}),
            }),
          ),
        );
        picture.sourceUrl = sourceUrl;
        this.#cdr.markForCheck();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }
}
