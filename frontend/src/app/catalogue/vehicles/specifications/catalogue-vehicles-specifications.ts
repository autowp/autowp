import type {SafeHtml} from '@angular/platform-browser';
import type {GetSpecificationsResponse, Item} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {DomSanitizer} from '@angular/platform-browser';
import {ActivatedRoute} from '@angular/router';
import {ItemFields} from '@grpc/spec.pb';
import {JsonApi} from '@services/json-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {errorMessage, isNotFoundError, notFoundError} from 'app/api-error';
import {vehicleRoute} from 'app/catalogue/vehicles/vehicle-route';
import {map} from 'rxjs';

import type {CatalogueData} from '../../catalogue-service';

import {CatalogueService} from '../../catalogue-service';
import {VehicleBreadcrumbs} from '../vehicle-breadcrumbs';

@Component({
  selector: 'app-catalogue-vehicles-specifications',
  imports: [VehicleBreadcrumbs, ResourceStatus],
  templateUrl: './catalogue-vehicles-specifications.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueVehiclesSpecifications {
  readonly #jsonApi = inject(JsonApi);
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);
  readonly #catalogueService = inject(CatalogueService);
  readonly #notFound = inject(NotFoundService);
  readonly #sanitizer = inject(DomSanitizer);
  readonly #languageService = inject(LanguageService);

  readonly #vehicleRoute = vehicleRoute(this.#route);

  // Missing/unresolvable brand or path segments are surfaced by resolveCatalogue$ itself as a
  // NOT_FOUND resource error - see the constructor effect() below, which is the single place that
  // navigates off this resource's (and htmlResource's) error() signal.
  //
  // `id` is suffixed with the brand/path/type route params read once at construction time - see
  // the identical note on CatalogueVehicles.catalogueResource in ../catalogue-vehicles.ts.
  protected readonly catalogueResource = rxResource({
    id: `catalogue-vehicles-specifications-catalogue-${this.#vehicleRoute.key()}`,
    stream: (): Observable<CatalogueData> =>
      this.#catalogueService.resolveCatalogue$(
        this.#route,
        new ItemFields({
          hasChildSpecs: true,
          hasSpecs: true,
        }),
      ),
  });

  // Reading a resource's value() while it's in an error state throws - every other computed()
  // and resource params() below that needs catalogueResource's data reads it through this signal
  // instead of the resource directly, so a real (non-NOT_FOUND) failure here degrades the rest of
  // the page to its "no data yet" branches instead of taking the whole component down. The error
  // itself is shown inline in the template (catalogue-vehicles-specifications.html), not swallowed here.
  protected readonly catalogueData = computed(() =>
    this.catalogueResource.hasValue() ? this.catalogueResource.value() : undefined,
  );

  protected readonly item = computed<Item | undefined>(() => {
    const data = this.catalogueData();
    const item = data?.path.at(-1)?.item;
    return item ?? undefined;
  });

  protected readonly htmlResource = rxResource({
    id: `catalogue-vehicles-specifications-html-${this.#vehicleRoute.key()}`,
    params: () => this.item(),
    stream: ({params: item}): Observable<SafeHtml> => {
      if (item.hasChildSpecs) {
        return (
          this.#jsonApi
            .getPublic<GetSpecificationsResponse.AsProtobufJSON>(
              `items/${encodeURIComponent(item.id)}/child-specifications`,
              {
                language: this.#languageService.language,
              },
            )
            // eslint-disable-next-line sonarjs/no-angular-bypass-sanitization -- Preserve the specification table markup rendered by the backend.
            .pipe(map((response) => this.#sanitizer.bypassSecurityTrustHtml(response.html)))
        );
      }

      if (item.hasSpecs) {
        return (
          this.#jsonApi
            .getPublic<GetSpecificationsResponse.AsProtobufJSON>(
              `items/${encodeURIComponent(item.id)}/specifications`,
              {language: this.#languageService.language},
            )
            // eslint-disable-next-line sonarjs/no-angular-bypass-sanitization -- Preserve the specification table markup rendered by the backend.
            .pipe(map((response) => this.#sanitizer.bypassSecurityTrustHtml(response.html)))
        );
      }

      return notFoundError();
    },
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.catalogueResource.error()) || isNotFoundError(this.htmlResource.error())) {
        this.#notFound.report();
        return;
      }

      const item = this.item();
      if (!item) {
        return;
      }

      this.#pageEnv.set({
        pageId: PageId.CATALOGUE_SPECIFICATIONS,
        title: $localize`Specifications of` + ' ' + item.nameText,
      });
    });
  }
}
