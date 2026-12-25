import type {OnInit} from '@angular/core';
import type {Item, User, VehicleType} from '@grpc/spec.pb';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {form, FormField} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {
  CommentTopicListOptions,
  DfDistanceListOptions,
  DfDistanceRequest,
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  ItemVehicleTypeListOptions,
  Picture,
  PictureFields,
  PictureItemFields,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PictureLicense,
  PictureListOptions,
  PictureModerVoteListOptions,
  PicturesRequest,
  PictureStatus,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle, NgbModal, NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {isPictureDate} from '@services/picture-date.guard';
import {PictureModerVoteService} from '@services/picture-moder-vote';
import {UserService} from '@services/user';
import {parseStringToGrpcDate} from '@services/utils';
import {VehicleTypeService} from '@services/vehicle-type';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {getPerspectiveTranslation, getVehicleTypeTranslation} from '@utils/translations';
import {createUserTypeahead} from 'app/users/user-typeahead';
import {
  catchError,
  debounceTime,
  defer,
  distinctUntilChanged,
  EMPTY,
  finalize,
  from,
  map,
  mergeMap,
  of,
  shareReplay,
  switchMap,
  tap,
  toArray,
} from 'rxjs';

import {APIPerspectiveService} from '../../api/perspective/perspective.service';
import {APIPictureModerVoteTemplateService} from '../../api/picture-moder-vote-template/picture-moder-vote-template.service';
import {chunkBy} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {Thumbnail} from '../../thumbnail/thumbnail/thumbnail';
import {ToastsService} from '../../toasts/toasts.service';
import {ModerPicturesBulkEditModal} from './bulk-edit-modal/moder-pictures-bulk-edit-modal';
import {BULK_MODERATION_CONCURRENCY} from './bulk-moderation';

type LicenseFilter = 'all-rights-reserved' | 'cc' | 'pd' | null;

const ccLicenses: PictureLicense[] = [
  PictureLicense.PICTURE_LICENSE_CC0,
  PictureLicense.PICTURE_LICENSE_CC_BY,
  PictureLicense.PICTURE_LICENSE_CC_BY_SA,
  PictureLicense.PICTURE_LICENSE_CC_BY_NC,
  PictureLicense.PICTURE_LICENSE_CC_BY_NC_SA,
  PictureLicense.PICTURE_LICENSE_CC_BY_ND,
  PictureLicense.PICTURE_LICENSE_CC_BY_NC_ND,
];

function licenseFilterToLicenses(filter: LicenseFilter): PictureLicense[] | undefined {
  switch (filter) {
    case 'all-rights-reserved':
      return [PictureLicense.PICTURE_LICENSE_ALL_RIGHTS_RESERVED];
    case 'cc':
      return ccLicenses;
    case 'pd':
      return [PictureLicense.PICTURE_LICENSE_PUBLIC_DOMAIN];
    default:
      return undefined;
  }
}

interface PerspectiveInList {
  name: string;
  value: 'null' | null | number;
}

interface VehicleTypeInPictures {
  deep: number;
  name: string;
  value: null | string;
}

function toPlainVehicleTypes(options: VehicleType[], deep: number): VehicleTypeInPictures[] {
  const result: VehicleTypeInPictures[] = [];
  for (const item of options) {
    result.push({
      deep,
      name: getVehicleTypeTranslation(item.name),
      value: item.id,
    });
    for (const subitem of toPlainVehicleTypes(item.childs ?? [], deep + 1)) {
      result.push(subitem);
    }
  }
  return result;
}

@Component({
  selector: 'app-moder-pictures',
  imports: [
    ResourceStatus,
    RouterLink,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    NgbTypeahead,
    Paginator,
    AsyncPipe,
    Thumbnail,
    FormField,
  ],
  templateUrl: './moder-pictures.html',
  styleUrl: './moder-pictures.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPictures implements OnInit {
  readonly #perspectiveService = inject(APIPerspectiveService);
  readonly #moderVoteService = inject(PictureModerVoteService);
  readonly #vehicleTypeService = inject(VehicleTypeService);
  readonly #route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #moderVoteTemplateService = inject(APIPictureModerVoteTemplateService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  readonly #userService = inject(UserService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #modalService = inject(NgbModal);

  protected readonly hasSelectedItem = signal(false);
  protected readonly bulkUpdating = signal(false);
  #selected = new Set<string>();

  protected readonly status = signal<null | string>(null);
  protected readonly statusOptions = [
    {
      name: $localize`any`,
      value: null,
    },
    {
      name: $localize`inbox`,
      value: 'inbox',
    },
    {
      name: $localize`accepted`,
      value: 'accepted',
    },
    {
      name: $localize`in delete queue`,
      value: 'removing',
    },
    {
      name: $localize`all, except removing`,
      value: 'custom1',
    },
  ];

  readonly #defaultVehicleTypeOptions: VehicleTypeInPictures[] = [
    {
      deep: 0,
      name: $localize`any`,
      value: null,
    },
  ];
  protected readonly vehicleTypeID = signal<null | string>(null);

  readonly #defaultPerspectiveOptions: PerspectiveInList[] = [
    {
      name: $localize`any`,
      value: null,
    },
    {
      name: $localize`empty`,
      value: 'null',
    },
  ];
  protected readonly perspectiveOptions$ = this.#perspectiveService.getPerspectives$().pipe(
    map((perspectives) =>
      this.#defaultPerspectiveOptions.slice(0).concat(
        perspectives.map((perspective) => ({
          name: getPerspectiveTranslation(perspective.name),
          value: perspective.id,
        })),
      ),
    ),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly perspectiveID = signal<'null' | null | number>(null);

  protected readonly commentsOptions = [
    {
      name: $localize`not matters`,
      value: null,
    },
    {
      name: $localize`has`,
      value: true,
    },
    {
      name: $localize`has no`,
      value: false,
    },
  ];
  protected readonly comments = signal<boolean | null>(null);

  protected readonly replaceOptions = [
    {
      name: $localize`not matters`,
      value: null,
    },
    {
      name: $localize`replaces`,
      value: true,
    },
    {
      name: $localize`without replaces`,
      value: false,
    },
  ];
  protected readonly replace = signal<boolean | null>(null);

  protected readonly copyrightsOptions = [
    {
      name: $localize`not matters`,
      value: null,
    },
    {
      name: $localize`has copyrights`,
      value: true,
    },
    {
      name: $localize`no copyrights`,
      value: false,
    },
  ];
  protected readonly copyrights = signal<boolean | null>(null);

  protected readonly licenseFilterOptions: {name: string; value: LicenseFilter}[] = [
    {
      name: $localize`not matters`,
      value: null,
    },
    {
      name: $localize`all rights reserved`,
      value: 'all-rights-reserved',
    },
    {
      name: $localize`CC`,
      value: 'cc',
    },
    {
      name: $localize`PD`,
      value: 'pd',
    },
  ];
  protected readonly licenseFilter = signal<LicenseFilter>(null);

  protected readonly requestsOptions = [
    {
      name: $localize`not matters`,
      value: null,
    },
    {
      name: $localize`none`,
      value: 0,
    },
    {
      name: $localize`has accept votes`,
      value: 1,
    },
    {
      name: $localize`has delete votes`,
      value: 2,
    },
    {
      name: $localize`has any`,
      value: 3,
    },
  ];
  protected readonly requests = signal<null | number>(null);

  protected readonly orderOptions: {name: string; value: PicturesRequest.Order}[] = [
    {
      name: $localize`Add date (new)`,
      value: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
    },
    {
      name: $localize`Add date (old)`,
      value: PicturesRequest.Order.ORDER_CREATED_AT_ASC,
    },
    {
      name: $localize`Resolution (large)`,
      value: PicturesRequest.Order.ORDER_RESOLUTION_DESC,
    },
    {
      name: $localize`Resolution (small)`,
      value: PicturesRequest.Order.ORDER_RESOLUTION_ASC,
    },
    {
      name: $localize`Filesize (large)`,
      value: PicturesRequest.Order.ORDER_FILESIZE_DESC,
    },
    {
      name: $localize`Filesize (small)`,
      value: PicturesRequest.Order.ORDER_FILESIZE_ASC,
    },
    {
      name: $localize`Commented`,
      value: PicturesRequest.Order.ORDER_COMMENTS,
    },
    {
      name: $localize`Views`,
      value: PicturesRequest.Order.ORDER_VIEWS,
    },
    {
      name: $localize`Moderator votes`,
      value: PicturesRequest.Order.ORDER_MODER_VOTES,
    },
    {
      name: $localize`Removing date`,
      value: PicturesRequest.Order.ORDER_REMOVING_DATE,
    },
    {
      name: $localize`Likes`,
      value: PicturesRequest.Order.ORDER_LIKES,
    },
    {
      name: $localize`Dislikes`,
      value: PicturesRequest.Order.ORDER_DISLIKES,
    },
  ];
  protected readonly order = signal<PicturesRequest.Order>(PicturesRequest.Order.ORDER_NONE);

  protected readonly similar = signal(false);
  protected readonly gps = signal<boolean | null>(null);
  protected readonly lost = signal(false);
  protected readonly specialName = signal(false);

  protected readonly ownerID = signal('');
  protected readonly ownerQuery = form(signal(''));
  protected readonly ownersDataSource = createUserTypeahead();

  protected readonly itemID = signal('');
  protected readonly itemQuery = form(signal(''));
  protected readonly itemsDataSource: (text$: Observable<string>) => Observable<Item[]> = (text$: Observable<string>) =>
    text$.pipe(
      debounceTime(200),
      switchMap((query) => {
        const trimmed = query.trim();
        if (trimmed === '') {
          return of([]);
        }

        const params = new ItemsRequest({
          fields: new ItemFields({
            nameHtml: true,
            nameText: true,
          }),
          language: this.#languageService.language,
          limit: 10,
        });
        const options = new ItemListOptions();
        if (trimmed.startsWith('#')) {
          const id = trimmed.slice(1);
          if (!/^[1-9]\d{0,18}$/u.test(id) || BigInt(id) > 9223372036854775807n) return of([]);
          options.id = id;
        } else {
          options.name = '%' + trimmed + '%';
        }
        params.options = options;

        return this.#itemsClient.list(params).pipe(
          map((response) => response.items ?? []),
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return of([]);
          }),
        );
      }),
    );

  protected readonly vehicleTypeOptions$ = this.#vehicleTypeService.getTypes$().pipe(
    map((types) => this.#defaultVehicleTypeOptions.concat(toPlainVehicleTypes(types, 0))),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly addedFrom = form(signal(''));

  protected readonly excludeItemID = signal('');
  protected readonly excludeItemQuery = form(signal(''));

  protected readonly invalidDate = computed(() => {
    const value = this.addedFrom().value();
    return !!value && !isPictureDate(value);
  });

  readonly #request = toSignal(
    this.#route.queryParamMap.pipe(
      distinctUntilChanged((a, b) => {
        if (!a.get('similar') || !b.get('similar')) return false;
        const keys = new Set([...a.keys, ...b.keys]);
        keys.delete('order');
        return [...keys].every((key) => a.get(key) === b.get(key));
      }),
      // eslint-disable-next-line sonarjs/cognitive-complexity -- Apply query parameters to the filter form and its request together.
      map((params) => {
        this.addedFrom().value.set(params.get('added_from') ?? '');
        const status = params.get('status');
        this.status.set(status === '' ? null : status);
        this.vehicleTypeID.set(params.get('vehicle_type_id') ? (params.get('vehicle_type_id') ?? '') : null);
        const perspectiveID = params.get('perspective_id');
        this.perspectiveID.set(perspectiveID === 'null' ? 'null' : Number.parseInt(perspectiveID ?? '', 10) || null);
        const itemID = params.get('item_id') ?? '';
        if (this.itemID() !== itemID) {
          this.itemID.set(itemID);
          this.itemQuery().value.set(itemID ? '#' + itemID : '');
        }
        const excludeItemID = params.get('exclude_item_id') ?? '';
        if (this.excludeItemID() !== excludeItemID) {
          this.excludeItemID.set(excludeItemID);
          this.excludeItemQuery().value.set(excludeItemID ? '#' + excludeItemID : '');
        }
        switch (params.get('comments')) {
          case '1':
          case 'true':
            this.comments.set(true);
            break;
          case 'false':
            this.comments.set(false);
            break;
          default:
            this.comments.set(null);
            break;
        }
        const ownerID = params.get('owner_id') ?? '';
        if (this.ownerID() !== ownerID) {
          this.ownerID.set(ownerID);
          this.ownerQuery().value.set(ownerID ? '#' + ownerID : '');
        }
        switch (params.get('replace')) {
          case 'false':
            this.replace.set(false);
            break;
          case 'true':
            this.replace.set(true);
            break;
          default:
            this.replace.set(null);
            break;
        }
        switch (params.get('copyrights')) {
          case 'false':
            this.copyrights.set(false);
            break;
          case 'true':
            this.copyrights.set(true);
            break;
          default:
            this.copyrights.set(null);
            break;
        }
        switch (params.get('license')) {
          case 'all-rights-reserved':
            this.licenseFilter.set('all-rights-reserved');
            break;
          case 'cc':
            this.licenseFilter.set('cc');
            break;
          case 'pd':
            this.licenseFilter.set('pd');
            break;
          default:
            this.licenseFilter.set(null);
            break;
        }
        this.requests.set(params.get('requests') ? Number.parseInt(params.get('requests') ?? '', 10) : null);
        this.specialName.set(!!params.get('special_name'));
        this.lost.set(!!params.get('lost'));
        this.gps.set(params.get('gps') ? true : null);
        this.similar.set(!!params.get('similar'));
        const order = this.orderOptions.find((option) => String(option.value) === params.get('order'));
        this.order.set(
          this.similar()
            ? PicturesRequest.Order.ORDER_DF_DISTANCE_SIMILARITY
            : (order?.value ?? PicturesRequest.Order.ORDER_CREATED_AT_DESC),
        );

        this.#selected = new Set<string>();
        this.hasSelectedItem.set(false);
        if (this.invalidDate()) return undefined;

        const statuses = this.convertStatuses(this.status());
        const vehicleTypeID = this.vehicleTypeID();
        const perspectiveIDVal = this.perspectiveID();

        const dfDistance = this.similar()
          ? new DfDistanceListOptions({
              dstPicture: statuses ? new PictureListOptions({statuses}) : undefined,
            })
          : undefined;
        const qParams = new PicturesRequest({
          fields: new PictureFields({
            commentsCount: true,
            dfDistance: dfDistance ? new DfDistanceRequest({limit: 1, options: dfDistance}) : undefined,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            pictureItem: new PictureItemsRequest({
              fields: new PictureItemFields({
                item: new ItemsRequest({
                  fields: new ItemFields({nameHtml: true}),
                }),
              }),
              options: new PictureItemListOptions({
                item: new ItemListOptions({
                  typeIds: [ItemType.ITEM_TYPE_VEHICLE, ItemType.ITEM_TYPE_BRAND, ItemType.ITEM_TYPE_PERSON],
                }),
                typeId: PictureItemType.PICTURE_ITEM_CONTENT,
              }),
            }),
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: this.#languageService.language,
          limit: 18,
          options: new PictureListOptions({
            addedFrom: this.addedFrom().value() ? parseStringToGrpcDate(this.addedFrom().value()) : undefined,
            commentTopic: this.comments() === true ? new CommentTopicListOptions({messagesGtZero: true}) : undefined,
            dfDistance,
            hasCopyrights: this.copyrights() === true,
            hasNoComments: this.comments() === false,
            hasNoCopyrights: this.copyrights() === false,
            hasNoPictureItem: this.lost(),
            hasNoPictureModerVote: this.requests() === 0,
            hasNoReplacePicture: this.replace() === false,
            hasPoint: this.gps() === true,
            hasSpecialName: this.specialName(),
            licenses: licenseFilterToLicenses(this.licenseFilter()),
            ownerId: this.ownerID(),
            pictureItem:
              vehicleTypeID || this.excludeItemID() || this.itemID() || perspectiveIDVal
                ? new PictureItemListOptions({
                    excludeAncestorOrSelfId: this.excludeItemID(),
                    hasNoPerspectiveId: perspectiveIDVal === 'null',
                    itemParentCacheAncestor: this.itemID()
                      ? new ItemParentCacheListOptions({parentId: this.itemID()})
                      : undefined,
                    itemVehicleType: vehicleTypeID
                      ? new ItemVehicleTypeListOptions({vehicleTypeId: vehicleTypeID})
                      : undefined,
                    perspectiveId: perspectiveIDVal && perspectiveIDVal !== 'null' ? perspectiveIDVal : undefined,
                  })
                : undefined,
            pictureModerVote:
              this.requests() === 1 || this.requests() === 2 || this.requests() === 3
                ? new PictureModerVoteListOptions({
                    voteGtZero: this.requests() === 1,
                    voteLteZero: this.requests() === 2,
                  })
                : undefined,
            replacePicture: this.replace() === true ? new PictureListOptions({}) : undefined,
            statuses: statuses,
          }),
          order: this.order(),
          page: pageNumber(params.getAll('page')),
          paginator: true,
        });

        return qParams;
      }),
    ),
    {requireSync: true},
  );
  protected readonly dataResource = rxResource({
    params: () => this.#request(),
    stream: ({params}) =>
      this.#picturesClient.getPictures(params).pipe(
        tap({
          error: (error: unknown) => {
            this.#toastService.handleError(error);
          },
        }),
        map((response) => {
          const items = response.items ?? [];
          const visible = new Set(items.map((picture) => picture.id));
          for (const id of this.#selected) {
            if (!visible.has(id)) this.#selected.delete(id);
          }
          this.hasSelectedItem.set(this.#selected.size > 0);
          const pictures = items.map((picture) => Object.assign(picture, {selected: this.#selected.has(picture.id)}));
          return {
            chunks: chunkBy<Picture>(pictures, 3),
            paginator: response.paginator,
            pictures,
          };
        }),
      ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  readonly #owners = rxResource({
    id: 'moder-pictures-owners',
    params: () =>
      this.data()
        ?.pictures.map((picture) => picture.ownerId)
        .filter((id) => id && id !== '0'),
    stream: ({params}) => this.#userService.getUserMap$(params).pipe(map((owners) => Object.fromEntries(owners))),
  });
  protected readonly owners = computed(() => (this.#owners.hasValue() ? this.#owners.value() : undefined));
  protected readonly busy = computed(() => this.invalidDate() || this.bulkUpdating() || this.dataResource.isLoading());

  protected readonly moderVoteTemplatesResource = this.#moderVoteTemplateService.getTemplatesResource();
  protected readonly moderVoteTemplateOptions = computed(() =>
    this.moderVoteTemplatesResource.hasValue() ? this.moderVoteTemplatesResource.value() : [],
  );

  protected readonly PicturesRequest = PicturesRequest;

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURES,
    });
  }

  protected onAddedFromChanged(): void {
    const value = this.addedFrom().value();
    if (this.invalidDate()) return;
    void this.#router.navigate([], {
      queryParams: {added_from: value || null, page: null},
      queryParamsHandling: 'merge',
    });
  }

  private convertStatuses(status: null | string): PictureStatus[] | undefined {
    switch (status) {
      case 'accepted':
        return [PictureStatus.PICTURE_STATUS_ACCEPTED];
      case 'custom1':
        return [PictureStatus.PICTURE_STATUS_INBOX, PictureStatus.PICTURE_STATUS_ACCEPTED];
      case 'inbox':
        return [PictureStatus.PICTURE_STATUS_INBOX];
      case 'removing':
        return [PictureStatus.PICTURE_STATUS_REMOVING];
    }

    return undefined;
  }

  protected onPictureSelect(active: boolean, picture: Picture) {
    if (active) {
      this.#selected.add(picture.id);
    } else {
      this.#selected.delete(picture.id);
    }
    this.hasSelectedItem.set(this.#selected.size > 0);
  }

  // Accept a bare string too: on a deep link the query params seed these controls with "#<id>"
  // (see the data$ pipe), and NgbTypeahead runs inputFormatter over that value as well.
  protected itemFormatter(x: Item | string) {
    return typeof x === 'string' ? x : x.nameText;
  }

  protected ownerFormatter(x: string | User) {
    return typeof x === 'string' ? x : x.name;
  }

  protected itemOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap (a generic typeahead event) - itemsDataSource above
    // is the only source feeding this typeahead, and it resolves Item[].
    const selected = e.item as Item;
    e.preventDefault();
    this.itemID.set(selected.id);
    this.itemQuery().value.set(selected.nameText);
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        item_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected excludeItemOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    const selected = e.item as Item;
    e.preventDefault();
    this.excludeItemID.set(selected.id);
    this.excludeItemQuery().value.set(selected.nameText);
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        exclude_item_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearItem(): void {
    this.itemQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        item_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearExcludeItem(): void {
    this.excludeItemQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        exclude_item_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected ownerOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    // e.item is typed `any` by ng-bootstrap - ownersDataSource above is the only source feeding
    // this typeahead, and it resolves User[].
    const selected = e.item as User;
    e.preventDefault();
    this.ownerID.set(selected.id);
    this.ownerQuery().value.set(selected.name);
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        owner_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearOwner(): void {
    this.ownerQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        page: null,
        owner_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected votePictures(pictures: Picture[], vote: number, reason: string) {
    this.moderatePictures(pictures, (picture) => this.#moderVoteService.vote$(picture.id, vote, reason));
  }

  protected acceptPictures(pictures: Picture[]) {
    this.moderatePictures(pictures, (picture) =>
      this.#picturesClient.updatePicture(
        new UpdatePictureRequest({
          picture: new Picture({id: picture.id, status: PictureStatus.PICTURE_STATUS_ACCEPTED}),
          updateMask: new FieldMask({paths: ['status']}),
        }),
      ),
    );
  }

  private moderatePictures(pictures: Picture[], update: (picture: Picture) => Observable<unknown>): void {
    if (this.busy()) {
      return;
    }

    const selection = this.#selected;
    const selected = pictures.filter((picture) => this.#selected.has(picture.id));
    if (selected.length === 0) {
      return;
    }

    this.bulkUpdating.set(true);
    // Finish the finite mutation batch even if the user leaves the page. Cancelling a request
    // does not establish whether the server committed it, so mutations are never retried here.
    from(selected)
      .pipe(
        mergeMap(
          (picture) =>
            defer(() => update(picture)).pipe(
              map(() => picture.id),
              catchError((error: unknown) => {
                this.#toastService.handleError(error);
                return EMPTY;
              }),
            ),
          BULK_MODERATION_CONCURRENCY,
        ),
        toArray(),
        finalize(() => {
          this.bulkUpdating.set(false);
        }),
      )
      .subscribe((completedIds) => {
        if (selection !== this.#selected) return;
        for (const id of completedIds) this.#selected.delete(id);
        this.hasSelectedItem.set(this.#selected.size > 0);
        this.dataResource.reload();
      });
  }

  protected openBulkEditModal(): void {
    if (this.busy()) {
      return;
    }

    const selection = this.#selected;
    const ids = this.data()
      ?.pictures.filter((picture) => selection.has(picture.id))
      .map((picture) => picture.id);
    if (!ids?.length) return;
    let canDismiss = () => true;
    const modalRef = this.#modalService.open(ModerPicturesBulkEditModal, {
      centered: true,
      size: 'lg',
      beforeDismiss: () => canDismiss(),
    });
    const componentRef = getModalComponentRef<ModerPicturesBulkEditModal>(modalRef);
    canDismiss = () => !componentRef.instance.saving();
    componentRef.setInput('pictureIds', ids);

    componentRef.instance.applied.subscribe((completed) => {
      if (selection !== this.#selected) return;
      for (const id of completed) this.#selected.delete(id);
      this.hasSelectedItem.set(this.#selected.size > 0);
      this.dataResource.reload();
    });
  }
}
