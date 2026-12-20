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
  GetUserRequest,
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
  UsersRequest,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient, UsersClient} from '@grpc/spec.pbsc';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle, NgbModal, NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PictureModerVoteService} from '@services/picture-moder-vote';
import {parseStringToGrpcDate} from '@services/utils';
import {VehicleTypeService} from '@services/vehicle-type';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getPerspectiveTranslation, getVehicleTypeTranslation} from '@utils/translations';
import {
  catchError,
  debounceTime,
  defer,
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
const BULK_MODERATION_CONCURRENCY = 4;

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
  readonly #usersClient = inject(UsersClient);
  readonly #picturesClient = inject(PicturesClient);
  readonly #modalService = inject(NgbModal);

  protected readonly hasSelectedItem = signal(false);
  protected readonly bulkUpdating = signal(false);
  #selected: string[] = [];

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
  protected readonly ownersDataSource: (text$: Observable<string>) => Observable<User[]> = (
    text$: Observable<string>,
  ) =>
    text$.pipe(
      debounceTime(200),
      switchMap((query) => {
        if (query === '') {
          return of([]);
        }

        if (query.startsWith('#')) {
          return this.#usersClient.getUser(new GetUserRequest({userId: query.substring(1) || ''})).pipe(
            catchError((err: unknown) => {
              this.#toastService.handleError(err);
              return EMPTY;
            }),
            map((user) => [user]),
          );
        }

        return this.#usersClient.getUsers(new UsersRequest({limit: 10, search: query})).pipe(
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return EMPTY;
          }),
          map((response) => response.items ?? []),
        );
      }),
    );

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
          const id = Number.parseInt(trimmed.substring(1), 10);
          if (id) {
            options.id = '' + id;
          }
        } else {
          options.name = '%' + trimmed + '%';
        }
        params.options = options;

        return this.#itemsClient.list(params).pipe(
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return EMPTY;
          }),
          map((response) => response.items ?? []),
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

  readonly #request = toSignal(
    this.#route.queryParamMap.pipe(
      // eslint-disable-next-line sonarjs/cognitive-complexity -- Apply query parameters to the filter form and its request together.
      map((params) => {
        this.addedFrom().value.set(params.get('added_from') ?? '');
        const status = params.get('status');
        this.status.set(status === '' ? null : status);
        this.vehicleTypeID.set(params.get('vehicle_type_id') ? (params.get('vehicle_type_id') ?? '') : null);
        const perspectiveID = params.get('perspective_id');
        this.perspectiveID.set(perspectiveID === 'null' ? 'null' : Number.parseInt(perspectiveID ?? '', 10) || null);
        this.itemID.set(params.get('item_id') ? (params.get('item_id') ?? '') : '');
        if (this.itemID() && !this.itemQuery().value()) {
          this.itemQuery().value.set('#' + this.itemID());
        }
        this.excludeItemID.set(params.get('exclude_item_id') ? (params.get('exclude_item_id') ?? '') : '');
        if (this.excludeItemID() && !this.excludeItemQuery().value()) {
          this.excludeItemQuery().value.set('#' + this.excludeItemID());
        }
        switch (params.get('comments')) {
          case 'false':
            this.comments.set(false);
            break;
          case 'true':
            this.comments.set(true);
            break;
          default:
            this.comments.set(null);
            break;
        }
        this.ownerID.set(params.get('owner_id') ?? '');
        if (this.ownerID() && !this.ownerQuery().value()) {
          this.ownerQuery().value.set('#' + this.ownerID());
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
        this.order.set(
          numericEnumValue(
            PicturesRequest.Order,
            Number.parseInt(params.get('order') ?? '', 10),
            PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          ),
        );
        this.addedFrom().value.set(params.get('added_from') ?? '');

        this.#selected = [];
        this.hasSelectedItem.set(false);

        const statuses = this.convertStatuses(this.status());
        const vehicleTypeID = this.vehicleTypeID();
        const perspectiveIDVal = this.perspectiveID();

        const qParams = new PicturesRequest({
          fields: new PictureFields({
            commentsCount: true,
            dfDistance: this.similar() ? new DfDistanceRequest({limit: 1}) : undefined,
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
            dfDistance: this.similar()
              ? new DfDistanceListOptions({
                  dstPicture: statuses ? new PictureListOptions({statuses}) : undefined,
                })
              : undefined,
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
              this.requests() === 1 ||
              this.requests() === 2 ||
              this.requests() === 3 ||
              this.order() === PicturesRequest.Order.ORDER_MODER_VOTES
                ? new PictureModerVoteListOptions({
                    voteGtZero: this.requests() === 1,
                    voteLteZero: this.requests() === 2,
                  })
                : undefined,
            replacePicture: this.replace() === true ? new PictureListOptions({}) : undefined,
            statuses: statuses,
          }),
          order: this.similar() ? PicturesRequest.Order.ORDER_DF_DISTANCE_SIMILARITY : this.order(),
          page: Number.parseInt(params.get('page') ?? '', 10),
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
          const pictures = (response.items ?? []).map((picture) =>
            Object.assign(picture, {selected: this.#selected.includes(picture.id)}),
          );
          return {
            chunks: chunkBy<Picture>(pictures, 3),
            paginator: response.paginator,
            pictures,
          };
        }),
      ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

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
    void this.#router.navigate([], {queryParams: {added_from: value || null}, queryParamsHandling: 'merge'});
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
      this.#selected.push(picture.id);
    } else {
      const index = this.#selected.indexOf(picture.id);
      if (index > -1) {
        this.#selected.splice(index, 1);
      }
    }
    this.hasSelectedItem.set(this.#selected.length > 0);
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
    this.itemQuery().value.set(selected.nameText);
    void this.#router.navigate([], {
      queryParams: {
        item_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected excludeItemOnSelect(e: NgbTypeaheadSelectItemEvent): void {
    const selected = e.item as Item;
    e.preventDefault();
    this.excludeItemQuery().value.set(selected.nameText);
    void this.#router.navigate([], {
      queryParams: {
        exclude_item_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearItem(): void {
    this.itemQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
        item_id: null,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearExcludeItem(): void {
    this.excludeItemQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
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
    this.ownerQuery().value.set(selected.name);
    void this.#router.navigate([], {
      queryParams: {
        owner_id: selected.id,
      },
      queryParamsHandling: 'merge',
    });
  }

  protected clearOwner(): void {
    this.ownerQuery().value.set('');
    void this.#router.navigate([], {
      queryParams: {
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
    if (this.bulkUpdating()) {
      return;
    }

    const selected = pictures.filter((picture) => this.#selected.includes(picture.id));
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
        const completed = new Set(completedIds);
        this.#selected = this.#selected.filter((id) => !completed.has(id));
        this.hasSelectedItem.set(this.#selected.length > 0);
        this.dataResource.reload();
      });
  }

  protected openBulkEditModal(): void {
    if (this.bulkUpdating()) {
      return;
    }

    const modalRef = this.#modalService.open(ModerPicturesBulkEditModal, {centered: true, size: 'lg'});
    const componentRef = getModalComponentRef<ModerPicturesBulkEditModal>(modalRef);
    componentRef.setInput('pictureIds', [...this.#selected]);

    componentRef.instance.applied.subscribe(() => {
      this.#selected = [];
      this.hasSelectedItem.set(false);
      this.dataResource.reload();
    });
  }
}
