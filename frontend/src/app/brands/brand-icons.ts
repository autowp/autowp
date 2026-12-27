import type {BrandIcons} from '@grpc/spec.pb';

import {DOCUMENT} from '@angular/common';
import {computed, effect, inject} from '@angular/core';
import {publicApiResource} from '@services/public-api-resource';

function addCSS(document: Document, url: string) {
  const cssId = 'brands-css';
  if (!document.getElementById(cssId)) {
    const head = document.head;
    const link = document.createElement('link');
    link.id = cssId;
    link.rel = 'stylesheet';
    link.type = 'text/css';
    link.href = url;
    link.media = 'all';
    head.appendChild(link);
  }
}

export function brandIcons() {
  const document = inject(DOCUMENT);
  const resource = publicApiResource<BrandIcons.AsProtobufJSON>(() => ({url: 'brands/icons'}));
  const icons = computed(() => (resource.hasValue() ? resource.value() : undefined));
  effect(() => {
    const data = icons();
    if (data) addCSS(document, data.css);
  });
  return icons;
}
