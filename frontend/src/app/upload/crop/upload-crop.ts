import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  Picture,
  PictureCrop,
  PictureFields,
  PictureListOptions,
  PicturesRequest,
  UpdatePictureRequest,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {hasGrpcStatus} from 'app/grpc';
import {ToastsService} from 'app/toasts/toasts.service';
import {StatusCode} from 'grpc-web-client/statuscode';
import {firstValueFrom} from 'rxjs';

import type {JcropCrop} from '../../jcrop/jcrop';

import {cropSummary, Jcrop} from '../../jcrop/jcrop';

@Component({
  selector: 'app-upload-crop',
  imports: [Jcrop, ResourceStatus],
  templateUrl: './upload-crop.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadCrop {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly #picturesClient = inject(PicturesClient);
  readonly #toasts = inject(ToastsService);
  readonly saving = signal(false);
  readonly changed = output<PictureCrop>();

  readonly picture = input.required<Picture>();

  protected readonly fullResource = rxResource({
    params: () => this.picture().id,
    stream: ({params: id}) =>
      this.#picturesClient.getPicture(
        new PicturesRequest({
          options: new PictureListOptions({id}),
          fields: new PictureFields({imageGalleryFull: true, image: true}),
        }),
      ),
  });

  protected readonly minSize: [number, number] = [400, 300];
  protected readonly jcrop = viewChild(Jcrop);

  protected aspect = '';
  protected resolution = '';
  private currentCrop: JcropCrop = {
    h: 0,
    w: 0,
    x: 0,
    y: 0,
  };

  protected initialCropFor(picture: Picture): JcropCrop {
    if (picture.image?.cropWidth && picture.image.cropHeight) {
      return {
        h: picture.image.cropHeight,
        w: picture.image.cropWidth,
        x: picture.image.cropLeft,
        y: picture.image.cropTop,
      };
    }

    return {h: picture.height, w: picture.width, x: 0, y: 0};
  }

  protected onCropChange(crop: JcropCrop): void {
    this.currentCrop = crop;
    const summary = cropSummary(crop);
    this.aspect = summary.aspect;
    this.resolution = summary.resolution;
    this.#cdr.markForCheck();
  }

  protected selectAll(): void {
    this.jcrop()?.selectAll();
  }

  protected async onSave(): Promise<void> {
    const {x, y, w, h} = this.currentCrop;
    if (this.saving() || !this.jcrop()?.ready() || !w || !h || !this.fullResource.hasValue()) return;
    const picture = this.fullResource.value();
    const initial = this.initialCropFor(picture);
    if (x === initial.x && y === initial.y && w === initial.w && h === initial.h) {
      this.activeModal.close();
      return;
    }
    this.saving.set(true);
    const crop = new PictureCrop({
      left: Math.round(x),
      top: Math.round(y),
      width: Math.round(w),
      height: Math.round(h),
    });
    try {
      await firstValueFrom(
        this.#picturesClient.updatePicture(
          new UpdatePictureRequest({
            picture: new Picture({id: picture.id, crop}),
            expectedCrop: new PictureCrop({left: initial.x, top: initial.y, width: initial.w, height: initial.h}),
            updateMask: new FieldMask({paths: ['crop']}),
          }),
        ),
      );
      this.changed.emit(crop);
      this.activeModal.close();
    } catch (error: unknown) {
      this.#toasts.handleError(error);
      if (hasGrpcStatus(error, StatusCode.ABORTED)) this.fullResource.reload();
    } finally {
      this.saving.set(false);
    }
  }
}
