import type {AttrAttribute} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {
  getAttrDescriptionTranslation,
  getAttrListOptionsTranslation,
  getAttrsTranslation,
  getUnitNameTranslation,
} from '@utils/translations';
import {combineLatest, distinctUntilChanged, EMPTY, map, of, shareReplay, switchMap, tap} from 'rxjs';

import type {AttrAttributeTreeItem} from '../../../api/attrs/attrs.service';

import {APIAttrsService} from '../../../api/attrs/attrs.service';

@Component({
  selector: 'app-moder-attrs-attribute',
  imports: [RouterLink, AsyncPipe],
  templateUrl: './moder-attrs-attribute.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerAttrsAttribute {
  readonly #attrsService = inject(APIAttrsService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #notFound = inject(NotFoundService);

  protected readonly getAttrDescriptionTranslation = getAttrDescriptionTranslation;

  readonly #attributeID$ = this.#route.paramMap.pipe(
    map((params) => params.get('id')),
    distinctUntilChanged(),
    switchMap((id) => {
      if (!id) {
        this.#notFound.report();
        return EMPTY;
      }
      return of(id);
    }),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly attribute$: Observable<AttrAttribute> = this.#attributeID$.pipe(
    switchMap((id) => this.#attrsService.getAttribute$(id)),
    switchMap((attribute) => {
      if (!attribute) {
        this.#notFound.report();
        return EMPTY;
      }
      return of(attribute);
    }),
    tap((attribute) => {
      this.#pageEnv.set({
        layout: {isAdminPage: true},
        pageId: PageId.MODER_ATTRIBUTE,
        title: getAttrsTranslation(attribute.name),
      });
    }),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  protected readonly attributes$: Observable<AttrAttributeTreeItem[]> = this.#attributeID$.pipe(
    switchMap((attributeID) => this.#attrsService.getAttributes$(null, attributeID)),
  );

  protected readonly listOptions$: Observable<string[]> = this.#attributeID$.pipe(
    switchMap((attributeID) => (attributeID ? this.#attrsService.getListOptions$(attributeID) : EMPTY)),
    map((response) => (response.items ?? []).map((l) => getAttrListOptionsTranslation(l.name))),
  );

  protected readonly typeOption$ = combineLatest([this.attribute$, this.#attrsService.attributeTypes$]).pipe(
    map(([attribute, options]) => options.find((o) => o.id === attribute.typeId)),
  );

  protected readonly typeMap$: Observable<Record<number, string>> = this.#attrsService.attributeTypes$.pipe(
    map((types) => {
      const typeMap: Record<string, string> = {};
      for (const item of types) {
        // typescript-eslint's type-checked linting reports item.id here as "error typed"
        // (effectively `any`), but `npx tsc --noEmit` on this file directly shows zero
        // diagnostics - a false positive from eslint's own type resolution, not a real type hole.
        // eslint-disable-next-line @typescript-eslint/no-unsafe-member-access -- The parser loses the generated attribute type in this loop.
        typeMap[item.id] = item.name;
      }
      return typeMap;
    }),
  );

  protected getUnitNameTranslation(id: string): string {
    return getUnitNameTranslation(id);
  }

  protected getAttrsTranslation(id: string): string {
    return getAttrsTranslation(id);
  }
}
