import type {Resource, Signal} from '@angular/core';
import type {Picture} from '@grpc/spec.pb';
import type {PageId} from '@services/page-id';

import {isPlatformBrowser} from '@angular/common';
import {effect, inject, PLATFORM_ID} from '@angular/core';
import {Meta} from '@angular/platform-browser';
import {
  ItemParentCacheListOptions,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PictureModerVoteRequest,
  PicturesRequest,
  PictureStatus,
  PicturesViewRequest,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {isNotFoundError} from 'app/grpc';

interface PictureScope {
  order: PicturesRequest.Order;
  pictureItem: PictureItemListOptions;
}

export function itemContentPictures(itemId: string, exact = false): PictureScope {
  return {
    order: PicturesRequest.Order.ORDER_PERSPECTIVES,
    pictureItem: new PictureItemListOptions({
      itemId: exact ? itemId : undefined,
      itemParentCacheAncestor: exact ? undefined : new ItemParentCacheListOptions({parentId: itemId}),
      typeId: PictureItemType.PICTURE_ITEM_CONTENT,
    }),
  };
}

export function picturePageRequest(language: string, identity: string, scope?: PictureScope): PicturesRequest {
  // The paginator uses the same item filter as the picture, without the current identity.
  return new PicturesRequest({
    fields: new PictureFields({
      copyrights: true,
      image: true,
      moderVoted: true,
      nameHtml: true,
      nameText: true,
      paginator: scope
        ? new PicturesRequest({
            options: new PictureListOptions({pictureItem: scope.pictureItem}),
            order: scope.order,
          })
        : undefined,
      pictureModerVotes: new PictureModerVoteRequest(),
      previewLarge: true,
      replaceable: new PicturesRequest({fields: new PictureFields({nameHtml: true})}),
      rights: true,
      subscribed: true,
      votes: true,
    }),
    language,
    options: new PictureListOptions({identity, pictureItem: scope?.pictureItem}),
  });
}

export function bindPicturePage(
  resource: Resource<Picture | undefined>,
  pageId: () => PageId,
  parentError?: Signal<unknown>,
): void {
  const meta = inject(Meta);
  const pageEnv = inject(PageEnvService);
  const notFound = inject(NotFoundService);
  const isBrowser = isPlatformBrowser(inject(PLATFORM_ID));
  const authenticated = inject(AuthService).authenticated;

  const pictures = inject(PicturesClient);
  let lastViewedId: string | undefined;

  effect(() => {
    if (isNotFoundError(parentError?.()) || isNotFoundError(resource.error())) {
      notFound.report();
      return;
    }
    if (!resource.hasValue()) return;
    const picture = resource.value();
    // SSR renders anonymously. Hide inbox pictures only once browser authentication has resolved.
    if (isBrowser && authenticated() === false && picture.status === PictureStatus.PICTURE_STATUS_INBOX) {
      notFound.report();
      return;
    }
    if (isBrowser && picture.id !== lastViewedId) {
      lastViewedId = picture.id;
      pictures.view(new PicturesViewRequest({pictureId: picture.id})).subscribe();
    }
    meta.updateTag({property: 'og:title', content: picture.nameText});
    if (picture.previewLarge) {
      meta.updateTag({property: 'og:image', content: picture.previewLarge.src});
    }
    pageEnv.set({pageId: pageId(), title: picture.nameText});
  });
}
