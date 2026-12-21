import type {Picture} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, ChangeDetectorRef, Component, inject, input, output, viewChild} from '@angular/core';
import {PictureCrop} from '@grpc/spec.pb';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';

import type {JcropCrop} from '../../jcrop/jcrop';

import {cropSummary, Jcrop} from '../../jcrop/jcrop';

@Component({
  selector: 'app-upload-crop',
  imports: [Jcrop],
  templateUrl: './upload-crop.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadCrop {
  protected readonly activeModal = inject(NgbActiveModal);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly changed = output<PictureCrop>();

  readonly picture = input.required<Picture>();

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

  protected onSave() {
    const {x, y, w, h} = this.currentCrop;
    this.changed.emit(
      new PictureCrop({
        left: Math.round(x),
        top: Math.round(y),
        width: Math.round(w),
        height: Math.round(h),
      }),
    );
    this.activeModal.close();
  }
}
