import type {DfDistance, Item, PictureItem, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe, DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, linkedSignal, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, maxLength, submit, validate} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  CreatePictureItemRequest,
  CreateTrafficBlacklistItemRequest,
  DeletePictureItemRequest,
  DeleteSimilarRequest,
  DeleteTrafficBlacklistItemRequest,
  DfDistanceFields,
  DfDistanceRequest,
  ItemFields,
  ItemListOptions,
  ItemParentCacheFields,
  ItemParentCacheListOptions,
  ItemParentCacheRequest,
  ItemRequest,
  ItemsRequest,
  ItemType,
  Picture,
  PictureFields,
  PictureIDRequest,
  PictureItemFields,
  PictureItemsRequest,
  PictureItemType,
  PictureLicense,
  PictureListOptions,
  PictureModerVoteRequest,
  PicturesRequest,
  PictureStatus,
  SetPictureItemItemIDRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient, TrafficClient} from '@grpc/spec.pbsc';
import {
  NgbDropdown,
  NgbDropdownMenu,
  NgbDropdownToggle,
  NgbModal,
  NgbProgressbar,
  NgbTooltip,
} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {IpService} from '@services/ip';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {browserWindow} from '@utils/browser-window';
import {pictureLicenseOptions} from '@utils/license-badge/license-badge';
import {LicenseHelpModal} from '@utils/license-help-modal/license-help-modal';
import {maxCodePoints} from '@utils/max-code-points';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {getPictureLicenseTranslation, pictureLicenseRequiresSourceUrl} from '@utils/translations';
import {hasGrpcStatus, isNotFoundError, notFoundError} from 'app/grpc';
import {MarkdownEdit} from 'app/markdown-edit/markdown-edit/markdown-edit';
import {PictureModerVote} from 'app/picture-moder-vote/picture-moder-vote/picture-moder-vote';
import {ToastsService} from 'app/toasts/toasts.service';
import {UserLink} from 'app/user/user/user-link';
import {banPeriods, createBanForm} from 'app/users/ban-form';
import {StatusCode} from 'grpc-web-client/statuscode';
import {NgDatePipesModule, NgMathPipesModule} from 'ngx-pipes';
import {RemarkModule} from 'ngx-remark';
import {
  catchError,
  defer,
  distinctUntilChanged,
  EMPTY,
  finalize,
  firstValueFrom,
  map,
  of,
  shareReplay,
  tap,
  throwError,
} from 'rxjs';
import {sprintf} from 'sprintf-js';

import {monthOptions} from '../../month-options';
import {ModerPicturesPerspectivePicker} from '../perspective-picker/moder-pictures-perspective-picker';
function settings(picture: Picture) {
  return {
    year: picture.takenDate?.year ? String(picture.takenDate.year) : '',
    month: String(picture.takenDate?.month ?? 0),
    day: String(picture.takenDate?.day ?? 0),
    specialName: picture.specialName,
  };
}

function validDay(year: number, month: number, day: number): boolean {
  if (!day) return true;
  if (!month) return false;
  const date = new Date(0);
  date.setUTCFullYear(year || 2000, month - 1, day);
  return date.getUTCDate() === day;
}

function similarFields() {
  return new DfDistanceRequest({
    fields: new DfDistanceFields({
      dstPicture: new PicturesRequest({fields: new PictureFields({thumbMedium: true})}),
    }),
    limit: 1,
  });
}

@Component({
  selector: 'app-moder-pictures-item',
  imports: [
    ResourceStatus,
    FormField,
    RouterLink,
    NgbTooltip,
    ModerPicturesPerspectivePicker,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    NgbProgressbar,
    MarkdownEdit,
    UserLink,
    AsyncPipe,
    DatePipe,
    NgMathPipesModule,
    NgDatePipesModule,
    TimeAgoPipe,
    PictureModerVote,
    RemarkModule,
  ],
  templateUrl: './moder-pictures-item.html',
  styleUrl: './moder-pictures-item.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesItem {
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #languageService = inject(LanguageService);
  readonly #ipService = inject(IpService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #userService = inject(UserService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #toastService = inject(ToastsService);
  readonly #trafficClient = inject(TrafficClient);
  readonly #modalService = inject(NgbModal);
  readonly #window = browserWindow();

  protected readonly replaceLoading = signal(false);
  protected readonly pictureItemLoading = signal(false);
  protected readonly similarLoading = signal(false);
  protected readonly repairLoading = signal(false);
  protected readonly statusLoading = signal(false);
  protected readonly copyrightsLoading = signal(false);
  protected readonly specialNameLoading = signal(false);
  protected readonly licenseLoading = signal(false);

  protected readonly id = toSignal(
    this.#route.paramMap.pipe(
      map((params) => params.get('id') ?? ''),
      distinctUntilChanged(),
      tap((id) => {
        this.#pageEnv.set({
          layout: {isAdminPage: true},
          pageId: PageId.MODER_PICTURE,
          title: $localize`Picture №${id}`,
        });
      }),
      shareReplay({bufferSize: 1, refCount: false}),
    ),
    {requireSync: true},
  );

  #loaded?: Picture;
  readonly #settingsModel = signal({year: '', month: '0', day: '0', specialName: ''});
  protected readonly settingsForm = form(this.#settingsModel, (path) => {
    maxCodePoints(path.specialName, 255);
    maxLength(path.year, 4);
    validate(path.year, ({value}) =>
      value() !== '' && (!/^\d{1,4}$/u.test(value()) || Number(value()) < 1) ? {kind: 'year'} : undefined,
    );
    validate(path.day, ({value, valueOf}) =>
      validDay(Number(valueOf(path.year)), Number(valueOf(path.month)), Number(value())) ? undefined : {kind: 'day'},
    );
    disabled(path, {when: () => this.specialNameLoading()});
  });
  readonly #licenseModel = signal({license: '0', sourceUrl: ''});
  protected readonly licenseForm = form(this.#licenseModel, (path) => {
    maxCodePoints(path.sourceUrl, 500);
    disabled(path, {when: () => this.licenseLoading()});
  });
  protected readonly selectedLicense = computed(() =>
    numericEnumValue(PictureLicense, Number(this.#licenseModel().license), PictureLicense.PICTURE_LICENSE_UNKNOWN),
  );

  readonly #copyrightsModel = signal('');
  protected readonly copyrightsForm = form(this.#copyrightsModel, (path) => {
    maxCodePoints(path, 65536);
    disabled(path, {when: () => this.copyrightsLoading()});
  });

  protected readonly pictureResource = rxResource({
    params: () => this.id(),
    stream: ({params: id}) =>
      defer(() =>
        !/^[1-9]\d*$/u.test(id)
          ? notFoundError()
          : this.#picturesClient.getPicture(
              new PicturesRequest({
                fields: new PictureFields({
                  acceptedCount: true,
                  copyrights: true,
                  dfDistance: similarFields(),
                  exif: true,
                  image: true,
                  isLast: true,
                  moderVoted: true,
                  pictureItem: new PictureItemsRequest({
                    fields: new PictureItemFields({
                      item: new ItemsRequest({
                        fields: new ItemFields({
                          nameHtml: true,
                        }),
                      }),
                      itemParentCacheAncestor: new ItemParentCacheRequest({
                        fields: new ItemParentCacheFields({
                          parentItem: new ItemsRequest({
                            fields: new ItemFields({nameHtml: true}),
                          }),
                        }),
                        options: new ItemParentCacheListOptions({
                          itemsByParentId: new ItemListOptions({
                            typeId: ItemType.ITEM_TYPE_BRAND,
                          }),
                        }),
                      }),
                    }),
                  }),
                  pictureModerVotes: new PictureModerVoteRequest(),
                  replaceable: new PicturesRequest(),
                  rights: true,
                  siblings: new PicturesRequest({fields: new PictureFields({nameText: true})}),
                  specialName: true,
                  thumbMedium: true,
                  views: true,
                }),
                language: this.#languageService.language,
                options: new PictureListOptions({id}),
              }),
            ),
      ).pipe(
        catchError((error: unknown) => {
          if (isNotFoundError(error)) this.#notFound.report();
          else this.#toastService.handleError(error);
          return throwError(() => error);
        }),
        tap((picture) => {
          this.populateForms(picture);
        }),
      ),
  });
  protected readonly picture = computed(() =>
    this.pictureResource.hasValue() ? this.pictureResource.value() : undefined,
  );

  protected readonly changeStatusUserResource = rxResource({
    params: () => this.picture() ?? null,
    stream: ({params}) =>
      params === null
        ? of(undefined)
        : defer(() => {
            const picture = params;
            return defer(() => this.#userService.getUser$(picture.changeStatusUserId, {authenticated: true}));
          }),
  });
  protected readonly changeStatusUser = computed(() =>
    this.changeStatusUserResource.hasValue() ? this.changeStatusUserResource.value() : undefined,
  );

  protected readonly ownerResource = rxResource({
    params: () => this.picture() ?? null,
    stream: ({params}) =>
      params === null
        ? of(undefined)
        : defer(() => {
            const picture = params;
            return defer(() => this.#userService.getUser$(picture.ownerId, {authenticated: true}));
          }),
  });
  protected readonly owner = computed(() => (this.ownerResource.hasValue() ? this.ownerResource.value() : undefined));

  protected readonly ipResource = rxResource({
    params: () => {
      const ip = this.picture()?.ipAddress;
      return ip === '' ? undefined : ip;
    },
    stream: ({params: ip}) => this.#ipService.getIp$(ip, ['blacklist', 'rights']).pipe(catchError(() => of(null))),
  });
  protected readonly ip = computed(() => (this.ipResource.hasValue() ? this.ipResource.value() : undefined));

  readonly #lastItemId = linkedSignal(() => {
    if (!this.picture()?.rights?.move) return undefined;
    try {
      return this.#window?.localStorage.getItem('last_item') ?? undefined;
    } catch {
      return undefined;
    }
  });
  protected readonly lastItemResource = rxResource({
    params: this.#lastItemId,
    stream: ({params: id}) =>
      this.#itemsClient.item(
        new ItemRequest({
          fields: new ItemFields({nameHtml: true}),
          id,
          language: this.#languageService.language,
        }),
      ),
  });
  protected readonly lastItem = computed(() =>
    this.lastItemResource.hasValue() ? this.lastItemResource.value() : undefined,
  );
  protected readonly canAddContent = computed(() => {
    const item = this.lastItem();
    return (
      !!item && item.itemTypeId !== ItemType.ITEM_TYPE_COPYRIGHT && !this.hasItem(PictureItemType.PICTURE_ITEM_CONTENT)
    );
  });
  protected readonly hasAuthor = computed(() => this.hasItem(PictureItemType.PICTURE_ITEM_AUTHOR));
  protected readonly hasCopyright = computed(() => this.hasItem(PictureItemType.PICTURE_ITEM_COPYRIGHTS));

  readonly #hiddenMatch = linkedSignal({source: this.picture, computation: (): string | undefined => undefined});
  readonly #historyLookup = linkedSignal({source: this.picture, computation: (): string | undefined => undefined});
  protected readonly similarResource = rxResource({
    params: this.#hiddenMatch,
    stream: ({params: id}) =>
      this.#picturesClient.getPicture(
        new PicturesRequest({
          options: new PictureListOptions({id}),
          fields: new PictureFields({dfDistance: similarFields()}),
        }),
      ),
  });
  protected readonly similar = computed(() => {
    if (this.#hiddenMatch())
      return !this.similarResource.isLoading() && this.similarResource.hasValue()
        ? this.similarResource.value().dfDistances?.items
        : undefined;
    return this.picture()?.dfDistances?.items;
  });

  protected readonly historyResource = rxResource({
    params: this.#historyLookup,
    stream: ({params: id}) =>
      this.#picturesClient.getPicture(new PicturesRequest({options: new PictureListOptions({id})})),
  });
  protected readonly historyId = computed(() => {
    const id = this.picture()?.copyrightsTextId;
    if (id) return id;
    return this.historyResource.hasValue() ? this.historyResource.value().copyrightsTextId : 0;
  });

  protected readonly banPeriods = banPeriods;
  protected readonly banForm = createBanForm();

  protected readonly licenseOptions: {label: string; value: PictureLicense}[] = pictureLicenseOptions.map((value) => ({
    label: getPictureLicenseTranslation(value.toString()),
    value,
  }));

  protected readonly monthOptions = monthOptions(this.#languageService.language, 0);
  protected readonly dayOptions: {
    name: string;
    value: null | number;
  }[];

  protected readonly ItemType = ItemType;
  protected readonly PictureItemType = PictureItemType;
  protected readonly PictureStatus = PictureStatus;

  constructor() {
    this.dayOptions = [
      {
        name: '--',
        value: 0,
      },
    ];
    for (let i = 1; i <= 31; i++) {
      this.dayOptions.push({
        name: sprintf('%02d', i),
        value: i,
      });
    }
  }

  protected getUser$(id: string): Observable<null | User> {
    return this.#userService.getUser$(id, {authenticated: true});
  }

  protected pictureVoted() {
    this.pictureResource.reload();
  }

  private populateForms(picture: Picture) {
    const previous = this.#loaded?.id === picture.id ? this.#loaded : undefined;
    const model = this.#settingsModel();
    const next = settings(picture);
    if (previous) {
      const old = settings(previous);
      if (model.specialName !== old.specialName) next.specialName = model.specialName;
      if (model.year !== old.year || model.month !== old.month || model.day !== old.day) {
        next.year = model.year;
        next.month = model.month;
        next.day = model.day;
      }
    }
    this.#settingsModel.set(next);
    if (!previous || previous.copyrights === this.#copyrightsModel()) this.#copyrightsModel.set(picture.copyrights);
    const draft = this.#licenseModel();
    this.#licenseModel.set({
      license: previous && String(previous.license) !== draft.license ? draft.license : String(picture.license),
      sourceUrl: previous && previous.sourceUrl !== draft.sourceUrl ? draft.sourceUrl : picture.sourceUrl,
    });
    this.#loaded = picture;
  }

  private hasItem(type: PictureItemType): boolean {
    const id = this.lastItem()?.id;
    return !!this.picture()?.pictureItems?.items?.some((item) => item.itemId === id && item.type === type);
  }

  private rememberItem(id: string) {
    this.#lastItemId.set(id);
    try {
      this.#window?.localStorage.setItem('last_item', id);
    } catch {
      // Storage can be unavailable in private browsing.
    }
  }

  private async changeLink(id: string, request: Observable<unknown>, lastItem?: string) {
    if (this.pictureItemLoading() || this.pictureResource.isLoading() || this.id() !== id) return;
    this.pictureItemLoading.set(true);
    try {
      await firstValueFrom(request);
      if (id !== this.id()) return;
      if (lastItem) this.rememberItem(lastItem);
      this.pictureResource.reload();
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.pictureItemLoading.set(false);
    }
  }

  protected addItem(id: string, item: Item, type: PictureItemType) {
    void this.changeLink(
      id,
      this.#picturesClient.createPictureItem(
        new CreatePictureItemRequest({
          itemId: item.id,
          pictureId: id,
          type,
        }),
      ),
      item.id,
    );
  }

  protected moveItem(id: string, type: PictureItemType, srcItemId: string, dstItemId: string) {
    void this.changeLink(
      id,
      this.#picturesClient.setPictureItemItemID(
        new SetPictureItemItemIDRequest({
          itemId: srcItemId,
          newItemId: dstItemId,
          pictureId: id,
          type,
        }),
      ),
      dstItemId,
    );
  }

  protected deletePictureItem(item: PictureItem) {
    void this.changeLink(
      item.pictureId,
      this.#picturesClient.deletePictureItem(
        new DeletePictureItemRequest({
          itemId: item.itemId,
          pictureId: item.pictureId,
          type: item.type,
        }),
      ),
    );
  }

  protected saveSpecialName(picture: Picture) {
    if (this.specialNameLoading() || this.settingsForm().invalid()) return;
    const model = this.#settingsModel();
    const takenDate = {year: Number(model.year), month: Number(model.month), day: Number(model.day)};
    const old = settings(picture);
    const paths = [];
    if (model.specialName !== old.specialName) paths.push('special_name');
    if (model.year !== old.year || model.month !== old.month || model.day !== old.day) paths.push('taken_date');
    if (!paths.length) return;
    const patch = new Picture({id: picture.id, specialName: model.specialName, takenDate});
    this.specialNameLoading.set(true);
    this.#picturesClient
      .updatePicture(
        new UpdatePictureRequest({
          picture: patch,
          updateMask: new FieldMask({paths}),
        }),
      )
      .pipe(
        catchError((error: unknown) => {
          this.specialNameLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          picture.specialName = patch.specialName;
          picture.takenDate = patch.takenDate;
          this.specialNameLoading.set(false);
        },
      });
  }

  protected saveCopyrights(picture: Picture) {
    if (this.copyrightsLoading() || this.copyrightsForm().invalid()) return;
    const copyrights = this.#copyrightsModel();
    this.copyrightsLoading.set(true);

    this.#picturesClient
      .updatePicture(
        new UpdatePictureRequest({
          picture: new Picture({copyrights, id: picture.id}),
          updateMask: new FieldMask({paths: ['copyrights']}),
        }),
      )
      .pipe(
        catchError((error: unknown) => {
          this.copyrightsLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          picture.copyrights = copyrights;
          if (!picture.copyrightsTextId && copyrights && this.picture() === picture)
            this.#historyLookup.set(picture.id);
          this.copyrightsLoading.set(false);
        },
      });
  }

  protected licenseNeedsSource(license: PictureLicense, sourceUrl: string): boolean {
    return pictureLicenseRequiresSourceUrl(license.toString()) && sourceUrl.trim() === '';
  }

  protected showLicenseHelp(): void {
    this.#modalService.open(LicenseHelpModal, {centered: true, size: 'lg'});
  }

  protected saveLicense(picture: Picture) {
    if (
      this.licenseLoading() ||
      this.licenseForm().invalid() ||
      this.licenseNeedsSource(this.selectedLicense(), this.#licenseModel().sourceUrl)
    ) {
      return;
    }

    const license = this.selectedLicense();
    const sourceUrl = this.#licenseModel().sourceUrl;
    const paths = [];
    if (license !== picture.license) paths.push('license');
    if (sourceUrl !== picture.sourceUrl) paths.push('source_url');
    if (!paths.length) return;
    this.licenseLoading.set(true);

    this.#picturesClient
      .updatePicture(
        new UpdatePictureRequest({
          picture: new Picture({id: picture.id, license, sourceUrl}),
          updateMask: new FieldMask({paths}),
        }),
      )
      .pipe(
        catchError((error: unknown) => {
          this.licenseLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          picture.license = license;
          picture.sourceUrl = sourceUrl;
          this.licenseLoading.set(false);
        },
      });
  }

  private setPictureStatus(id: string, status: PictureStatus) {
    if (this.statusLoading() || this.pictureResource.isLoading()) return;
    this.statusLoading.set(true);
    this.#picturesClient
      .updatePicture(
        new UpdatePictureRequest({picture: new Picture({id, status}), updateMask: new FieldMask({paths: ['status']})}),
      )
      .pipe(
        catchError((err: unknown) => {
          this.#toastService.handleError(err);
          return EMPTY;
        }),
        // finalize, not error/next: catchError turns a failed call into a completion, so a
        // subscribe without a `complete` handler would otherwise leave the spinner stuck.
        finalize(() => {
          this.statusLoading.set(false);
        }),
      )
      .subscribe(() => {
        this.pictureResource.reload();
      });
  }

  protected unacceptPicture(id: string) {
    this.setPictureStatus(id, PictureStatus.PICTURE_STATUS_INBOX);
  }

  protected acceptPicture(id: string) {
    this.setPictureStatus(id, PictureStatus.PICTURE_STATUS_ACCEPTED);
  }

  protected deletePicture(id: string) {
    this.setPictureStatus(id, PictureStatus.PICTURE_STATUS_REMOVING);
  }

  protected restorePicture(id: string) {
    this.setPictureStatus(id, PictureStatus.PICTURE_STATUS_INBOX);
  }

  protected normalizePicture(id: string) {
    this.repairLoading.set(true);
    this.#picturesClient
      .normalize(new PictureIDRequest({id}))
      .pipe(
        catchError((error: unknown) => {
          this.repairLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          this.pictureResource.reload();
          this.repairLoading.set(false);
        },
      });
  }

  protected flopPicture(id: string) {
    this.repairLoading.set(true);
    this.#picturesClient
      .flop(new PictureIDRequest({id}))
      .pipe(
        catchError((error: unknown) => {
          this.repairLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          this.pictureResource.reload();
          this.repairLoading.set(false);
        },
      });
  }

  protected repairPicture(id: string) {
    this.repairLoading.set(true);
    this.#picturesClient
      .repair(new PictureIDRequest({id}))
      .pipe(
        catchError((error: unknown) => {
          this.repairLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          this.pictureResource.reload();
          this.repairLoading.set(false);
        },
      });
  }

  protected correctFileNames(id: string) {
    this.repairLoading.set(true);
    this.#picturesClient
      .correctFileNames(new PictureIDRequest({id}))
      .pipe(
        catchError((error: unknown) => {
          this.repairLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          this.pictureResource.reload();
          this.repairLoading.set(false);
        },
      });
  }

  protected cancelSimilar(dfDistance: DfDistance) {
    if (this.similarLoading() || this.similarResource.isLoading() || this.pictureResource.isLoading()) return;
    this.similarLoading.set(true);
    this.#picturesClient
      .deleteSimilar(new DeleteSimilarRequest({id: dfDistance.srcPictureId, similarPictureId: dfDistance.dstPictureId}))
      .pipe(
        catchError((error: unknown) => {
          this.similarLoading.set(false);
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          if (this.picture()?.id === dfDistance.srcPictureId) {
            if (this.#hiddenMatch()) this.similarResource.reload();
            else this.#hiddenMatch.set(dfDistance.srcPictureId);
          }
          this.similarLoading.set(false);
        },
      });
  }

  protected async decideReplacement(id: string, accept: boolean) {
    if (this.replaceLoading() || this.pictureResource.isLoading() || id !== this.id()) return;
    this.replaceLoading.set(true);
    try {
      const request = new PictureIDRequest({id});
      await firstValueFrom(
        accept ? this.#picturesClient.acceptReplacePicture(request) : this.#picturesClient.clearReplacePicture(request),
      );
      if (id === this.id()) this.pictureResource.reload();
    } catch (error: unknown) {
      if (id === this.id() && hasGrpcStatus(error, StatusCode.FAILED_PRECONDITION, StatusCode.NOT_FOUND)) {
        this.pictureResource.reload();
      }
      this.#toastService.handleError(error);
    } finally {
      this.replaceLoading.set(false);
    }
  }

  protected removeFromBlacklist(ip: string) {
    this.#trafficClient
      .deleteTrafficBlacklistItem(new DeleteTrafficBlacklistItemRequest({ipAddress: ip}))
      .pipe(
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe({
        next: () => {
          this.ipResource.reload();
        },
      });
  }

  protected addToBlacklist(ip: string) {
    void submit(this.banForm, async () => {
      try {
        await firstValueFrom(
          this.#trafficClient.createTrafficBlacklistItem(
            new CreateTrafficBlacklistItemRequest({
              item: {
                ipAddress: ip,
                period: Number(this.banForm().value().period),
                reason: this.banForm().value().reason,
              },
            }),
          ),
        );
        this.ipResource.reload();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }
}
