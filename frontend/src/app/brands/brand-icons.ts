import {DOCUMENT} from '@angular/common';
import {computed, effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ItemsClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';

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
  const items = inject(ItemsClient);
  const resource = rxResource({
    id: 'brands-icons',
    stream: () => items.getBrandIcons(new Empty()),
  });
  const icons = computed(() => (resource.hasValue() ? resource.value() : undefined));
  effect(() => {
    const data = icons();
    if (data) addCSS(document, data.css);
  });
  return icons;
}
