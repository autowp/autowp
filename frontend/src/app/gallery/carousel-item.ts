import type {AfterViewInit} from '@angular/core';
import type {Picture, PictureItem} from '@grpc/models';

import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  ElementRef,
  inject,
  input,
  linkedSignal,
  signal,
} from '@angular/core';
import {DomSanitizer} from '@angular/platform-browser';
import {RouterLink} from '@angular/router';
import {PicturesVoteSummary} from '@grpc/models';
import {AuthService} from '@services/auth-service';
import {PictureActionsApi} from '@services/picture-actions-api';
import {NgMathPipesModule} from 'ngx-pipes';
import {catchError, EMPTY, finalize} from 'rxjs';

import {ToastsService} from '../toasts/toasts.service';
import {GalleryArea} from './gallery-area';
type ImageState = 'failed' | 'loaded' | 'loading';

interface Area {
  pictureItem: PictureItem;
  styles: Record<string, string>;
}

function boundsToStyle(bounds: Bounds): Record<string, string> {
  return {
    height: `${bounds.height}px`,
    left: `${bounds.left}px`,
    top: `${bounds.top}px`,
    width: `${bounds.width}px`,
  };
}

interface Bounds {
  height: number;
  left: number;
  top: number;
  width: number;
}

interface Dimension {
  height: number;
  width: number;
}

function bound(container: Dimension, content: Dimension): Dimension {
  const containerRatio = container.width / container.height;
  const contentRatio = content.width / content.height;

  let width: number;
  let height: number;
  if (contentRatio > containerRatio) {
    width = container.width;
    height = width / contentRatio;
  } else {
    height = container.height;
    width = height * contentRatio;
  }

  return {
    height,
    width,
  };
}

function boundCenter(container: Dimension, content: Dimension): Bounds {
  return {
    height: content.height,
    left: (container.width - content.width) / 2,
    top: (container.height - content.height) / 2,
    width: content.width,
  };
}

function maxBounds(bounds: Dimension, max: Dimension): Dimension {
  if (bounds.height > max.height || bounds.width > max.width) {
    return max;
  }
  return bounds;
}

@Component({
  selector: 'app-gallery-carousel-item',
  imports: [GalleryArea, RouterLink, NgMathPipesModule],
  templateUrl: './carousel-item.html',
  styleUrl: './carousel-item.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    '(window:resize)': 'onResize()',
  },
})
export class CarouselItem implements AfterViewInit {
  readonly #el = inject<ElementRef<HTMLElement>>(ElementRef);
  readonly #sanitizer = inject(DomSanitizer);
  readonly #pictureActions = inject(PictureActionsApi);

  readonly #auth = inject(AuthService);
  readonly #toastService = inject(ToastsService);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly item = input.required<Picture>();
  readonly prefix = input.required<string[]>();

  protected readonly authenticated = this.#auth.authenticated;

  protected readonly voting = signal(false);
  readonly #fullSource = computed(() => this.item().image && this.item().imageGalleryFull?.src);
  readonly #cropSource = computed(() => this.item().imageGallery?.src);
  protected readonly fullState = linkedSignal<ImageState>(() => (this.#fullSource() ? 'loading' : 'failed'));
  protected readonly cropState = linkedSignal<ImageState>(() => (this.#cropSource() ? 'loading' : 'failed'));
  readonly #preferCrop = linkedSignal({source: () => this.item().id, computation: () => true});
  protected readonly cropMode = computed(
    () => this.cropState() !== 'failed' && (this.#preferCrop() || this.fullState() === 'failed'),
  );

  protected readonly nameHtml = computed(() => {
    // eslint-disable-next-line sonarjs/no-angular-bypass-sanitization -- Preserve the markup in backend-formatted item names.
    return this.#sanitizer.bypassSecurityTrustHtml(this.item().nameHtml);
  });

  readonly #elSize = signal<Dimension>({height: 0, width: 0});

  readonly #offsetBounds = computed<Bounds | undefined>(() => {
    const item = this.item();
    if (!item.image || (this.fullState() === 'failed' && this.cropState() === 'failed')) {
      return undefined;
    }

    const crop = item.imageGallery;
    const refImage = crop && this.cropMode() ? crop : item.imageGalleryFull;

    if (refImage) {
      const cSize = this.#elSize();
      if (cSize.width === 0 || cSize.height === 0) {
        return undefined;
      }

      const bounds = maxBounds(
        bound(cSize, {
          height: refImage.height,
          width: refImage.width,
        }),
        {
          height: refImage.height,
          width: refImage.width,
        },
      );
      return boundCenter(cSize, bounds);
    }

    return undefined;
  });

  protected readonly cropStyle = computed<Record<string, string>>((): Record<string, string> => {
    const item = this.item();
    if (!item.image || !item.imageGallery) {
      return {};
    }

    const full = item.imageGalleryFull;
    const offsetBounds = this.#offsetBounds();
    if (!offsetBounds) {
      return {};
    }

    if (this.cropMode()) {
      return boundsToStyle(offsetBounds);
    }

    if (full) {
      const cSize = this.#elSize();
      const ih = item.image.height;
      const iw = item.image.width;
      const bounds = maxBounds(
        bound(cSize, {
          height: full.height,
          width: full.width,
        }),
        {
          height: full.height,
          width: full.width,
        },
      );
      return boundsToStyle({
        height: (bounds.height * item.image.cropHeight) / ih,
        left: offsetBounds.left + (item.image.cropLeft * bounds.width) / iw,
        top: offsetBounds.top + (item.image.cropTop * bounds.height) / ih,
        width: (bounds.width * item.image.cropWidth) / iw,
      });
    }

    return {};
  });

  protected readonly fullStyle = computed<Record<string, string> | undefined>(
    (): Record<string, string> | undefined => {
      const item = this.item();
      if (!item.image) {
        return undefined;
      }

      const crop = item.imageGallery;
      const offsetBounds = this.#offsetBounds();
      if (!offsetBounds) {
        return undefined;
      }

      let refBounds: Bounds | undefined = undefined;

      if (crop && this.cropMode()) {
        const cSize = this.#elSize();
        if (cSize.width <= 0 || cSize.height <= 0) {
          return undefined;
        }

        const bounds = maxBounds(
          bound(cSize, {
            height: crop.height,
            width: crop.width,
          }),
          {
            height: crop.height,
            width: crop.width,
          },
        );

        const ih = item.image.height;
        const iw = item.image.width;
        const fullWidth = (bounds.width / item.image.cropWidth) * iw;
        const fullHeight = (bounds.height / item.image.cropHeight) * ih;
        refBounds = {
          height: fullHeight,
          left: offsetBounds.left - (item.image.cropLeft * fullWidth) / iw,
          top: offsetBounds.top - (item.image.cropTop * fullHeight) / ih,
          width: fullWidth,
        };
      } else if (item.imageGalleryFull) {
        refBounds = offsetBounds;
      }

      if (!refBounds) {
        return undefined;
      }

      return boundsToStyle(refBounds);
    },
  );

  protected readonly areas = computed<Area[]>(() => {
    const item = this.item(),
      offsetBounds = this.#offsetBounds();

    if (!item.image || !offsetBounds) {
      return [];
    }

    let areaBounds = offsetBounds;
    const ih = item.image.height;
    const iw = item.image.width;
    const crop = item.imageGallery;

    if (crop && this.cropMode()) {
      const cSize = this.#elSize();
      const bounds = maxBounds(
        bound(cSize, {
          height: crop.height,
          width: crop.width,
        }),
        {
          height: crop.height,
          width: crop.width,
        },
      );
      const fullWidth = (bounds.width / item.image.cropWidth) * iw;
      const fullHeight = (bounds.height / item.image.cropHeight) * ih;
      areaBounds = {
        height: fullHeight,
        left: offsetBounds.left - (item.image.cropLeft * fullWidth) / iw,
        top: offsetBounds.top - (item.image.cropTop * fullHeight) / ih,
        width: fullWidth,
      };
    }

    return (item.pictureItems?.items ?? []).map((pictureItem) => {
      return {
        pictureItem: pictureItem,
        styles: boundsToStyle({
          height: ((pictureItem.crop?.height ?? 0) * areaBounds.height) / ih,
          left: areaBounds.left + ((pictureItem.crop?.left ?? 0) * areaBounds.width) / iw,
          top: areaBounds.top + ((pictureItem.crop?.top ?? 0) * areaBounds.height) / ih,
          width: ((pictureItem.crop?.width ?? 0) * areaBounds.width) / iw,
        }),
      };
    });
  });

  ngAfterViewInit(): void {
    this.onResize();
  }

  protected onResize() {
    this.#elSize.update(() => ({
      height: this.#el.nativeElement.clientHeight || 0,
      width: this.#el.nativeElement.clientWidth || 0,
    }));
  }

  protected toggleCrop() {
    this.#preferCrop.update((crop) => !crop);
  }

  protected vote(value: number) {
    if (!this.authenticated() || this.voting()) {
      return;
    }

    const picture = this.item();
    this.voting.set(true);
    this.#pictureActions
      .vote(picture.id, value)
      .pipe(
        finalize(() => {
          this.voting.set(false);
        }),
        catchError((error: unknown) => {
          this.#toastService.handleError(error);
          return EMPTY;
        }),
      )
      .subscribe((votes) => {
        picture.votes = PicturesVoteSummary.create(votes);
        this.#cdr.markForCheck();
      });
  }
}
