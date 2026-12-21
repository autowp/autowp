import type {OnInit} from '@angular/core';
import type {Item, Picture} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {ItemType} from '@grpc/spec.pb';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {requireRouteParent} from '@utils/require-route-parent';
import {Gallery} from 'app/gallery/gallery';
import {errorMessage, isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

import {CategoriesService} from '../../service';

@Component({
  selector: 'app-category-gallery',
  imports: [Gallery],
  templateUrl: './category-gallery.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CategoryGallery implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #notFound = inject(NotFoundService);
  readonly #categoriesService = inject(CategoriesService);

  protected readonly identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  readonly #categoryRoute = requireRouteParent(this.#route);
  protected readonly dataResource = rxResource({
    id: `categories-category-gallery-${this.#categoryRoute.snapshot.paramMap.get('category') ?? ''}-${this.#categoryRoute.snapshot.paramMap.get('path') ?? ''}`,
    stream: () => {
      return this.#categoriesService
        .categoryPipe$(this.#categoryRoute)
        .pipe(switchMap((data) => (data.current ? of(data) : notFoundError())));
    },
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (!this.identity() || isNotFoundError(this.dataResource.error())) {
        this.#notFound.report();
      }
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isGalleryPage: true},
      pageId: PageId.PICTURE,
      title: '', // data.picture.name_text,
    });
  }

  protected currentRouterLinkPrefix(category: Item | null, currentItem: Item, pathCatnames: string[]): null | string[] {
    if (!category) {
      return null;
    }

    if (currentItem.itemTypeId === ItemType.ITEM_TYPE_CATEGORY) {
      return ['/category', currentItem.catname];
    }

    return ['/category', category.catname].concat(pathCatnames);
  }

  protected pictureSelected(item: null | Picture) {
    if (item) {
      this.#pageEnv.set({
        layout: {isGalleryPage: true},
        pageId: PageId.PICTURE,
        title: item.nameText,
      });
    }
  }
}
