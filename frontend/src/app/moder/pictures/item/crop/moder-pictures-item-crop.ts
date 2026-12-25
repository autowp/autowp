import type {OnInit} from '@angular/core';

import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  linkedSignal,
  signal,
  viewChild,
} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, NavigationEnd, Router, RouterLink} from '@angular/router';
import {
  Picture,
  PictureCrop,
  PictureFields,
  PictureItem,
  PictureItemListOptions,
  PictureItemsRequest,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  UpdatePictureItemRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {hasGrpcStatus, isNotFoundError, notFoundError} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import {distinctUntilChanged, filter, firstValueFrom, forkJoin, map, of, startWith} from 'rxjs';

import type {JcropCrop} from '../../../../jcrop/jcrop.js';

import {cropSummary, Jcrop} from '../../../../jcrop/jcrop.js';
import {ToastsService} from '../../../../toasts/toasts.service';

@Component({
  selector: 'app-moder-pictures-item-crop',
  imports: [RouterLink, Jcrop, ResourceStatus],
  templateUrl: './moder-pictures-item-crop.html',
  styleUrl: './moder-pictures-item-crop.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesItemCrop implements OnInit {
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #toastService = inject(ToastsService);
  readonly #destroy = inject(DestroyRef);
  readonly #notFound = inject(NotFoundService);

  readonly #area = this.#route.snapshot.routeConfig?.path === 'area';
  protected readonly minSize: [number, number] = this.#area ? [50, 50] : [400, 300];
  protected readonly jcrop = viewChild(Jcrop);
  protected readonly saving = signal(false);

  // Read path and query together, including when both change in one navigation.
  readonly #target = toSignal(
    this.#router.events.pipe(
      filter((event) => event instanceof NavigationEnd),
      startWith(null),
      map(() => {
        const {paramMap, queryParamMap} = this.#route.snapshot;
        const id = paramMap.get('id') ?? '';
        const itemId = this.#area ? (queryParamMap.get('item_id') ?? '') : '';
        const type = numericEnumValue(
          PictureItemType,
          this.#area ? Number(queryParamMap.get('type')) : 0,
          PictureItemType.PICTURE_ITEM_UNKNOWN,
        );
        return {id, itemId, type};
      }),
      distinctUntilChanged((a, b) => a.id === b.id && a.itemId === b.itemId && a.type === b.type),
    ),
    {requireSync: true},
  );

  protected readonly resource = rxResource({
    params: this.#target,
    stream: ({params: {id, itemId, type}}) => {
      if (!/^[1-9]\d*$/u.test(id) || (this.#area && (!/^[1-9]\d*$/u.test(itemId) || !type))) return notFoundError();
      const picture = this.#picturesClient.getPicture(
        new PicturesRequest({
          fields: new PictureFields({image: true}),
          options: new PictureListOptions({id}),
        }),
      );
      const link = this.#area
        ? this.#picturesClient.getPictureItem(
            new PictureItemsRequest({
              options: new PictureItemListOptions({pictureId: id, itemId, typeId: type}),
            }),
          )
        : of(null);
      return forkJoin({picture, link});
    },
  });
  protected readonly data = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));
  protected readonly initial = computed(() => {
    const data = this.data();
    if (!data) return undefined;
    const source = data.link ?? data.picture.image;
    if (source && source.cropWidth > 0 && source.cropHeight > 0) {
      return {h: source.cropHeight, w: source.cropWidth, x: source.cropLeft, y: source.cropTop};
    }
    return {h: data.picture.height, w: data.picture.width, x: 0, y: 0};
  });
  protected readonly crop = linkedSignal<JcropCrop | undefined>(() => this.initial());
  protected readonly summary = computed(() => {
    const crop = this.crop();
    return crop ? cropSummary(crop) : undefined;
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.resource.error())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({layout: {isAdminPage: true}, pageId: PageId.MODER_PICTURE_AREA});
  }

  protected async saveCrop(): Promise<void> {
    const data = this.data();
    const crop = this.crop();
    const initial = this.initial();
    if (!data?.picture.image || !crop || !initial || this.saving() || !this.jcrop()?.ready()) return;
    if (crop.x === initial.x && crop.y === initial.y && crop.w === initial.w && crop.h === initial.h) {
      await this.#router.navigate(['/moder/pictures', data.picture.id]);
      return;
    }
    const {picture, link} = data;
    const source = link ?? picture.image;
    const expectedCrop = new PictureCrop({
      left: source?.cropLeft,
      top: source?.cropTop,
      width: source?.cropWidth,
      height: source?.cropHeight,
    });
    const left = Math.max(0, Math.round(crop.x));
    const top = Math.max(0, Math.round(crop.y));
    const width = Math.min(picture.width - left, Math.round(crop.w));
    const height = Math.min(picture.height - top, Math.round(crop.h));
    if (width <= 0 || height <= 0) return;

    const updateMask = new FieldMask({paths: ['crop']});
    const navigation = this.#router.lastSuccessfulNavigation();
    this.saving.set(true);
    try {
      const request = link
        ? this.#picturesClient.updatePictureItem(
            new UpdatePictureItemRequest({
              pictureItem: new PictureItem({
                pictureId: picture.id,
                itemId: link.itemId,
                type: link.type,
                cropLeft: left,
                cropTop: top,
                cropWidth: width,
                cropHeight: height,
              }),
              expectedCrop,
              updateMask,
            }),
          )
        : this.#picturesClient.updatePicture(
            new UpdatePictureRequest({
              picture: new Picture({id: picture.id, crop: new PictureCrop({left, top, width, height})}),
              expectedCrop,
              updateMask,
            }),
          );
      await firstValueFrom(request);
      if (
        !this.#destroy.destroyed &&
        !this.#router.currentNavigation() &&
        this.#router.lastSuccessfulNavigation() === navigation &&
        this.data() === data
      ) {
        await this.#router.navigate(['/moder/pictures', picture.id]);
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
      if (hasGrpcStatus(error, StatusCode.ABORTED) && this.data() === data) this.resource.reload();
    } finally {
      this.saving.set(false);
    }
  }
}
