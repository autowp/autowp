import type {Picture} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {Gallery} from 'app/gallery/gallery';

import {TwinsGroup} from '../twins-group';

@Component({
  selector: 'app-twins-group-gallery',
  imports: [Gallery],
  templateUrl: './twins-group-gallery.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupGallery {
  readonly #pageEnv = inject(PageEnvService);

  protected readonly groupData = inject(TwinsGroup).groupData;

  readonly identity = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });

  constructor() {
    effect(() => {
      const group = this.groupData();
      if (!group) return;
      this.#pageEnv.set({
        layout: {isGalleryPage: true},
        pageId: PageId.TWINS_GROUP_PICTURES,
        title: group.nameText,
      });
    });
  }

  protected pictureSelected(item: null | Picture) {
    if (item) {
      this.#pageEnv.set({
        layout: {isGalleryPage: true},
        pageId: PageId.TWINS_GROUP_PICTURES,
        title: item.nameText,
      });
    }
  }
}
