import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {DomSanitizer} from '@angular/platform-browser';
import {ActivatedRoute} from '@angular/router';
import {GetSpecificationsRequest, ItemFields, ItemRequest} from '@grpc/spec.pb';
import {AttrsClient, ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {requireRouteParent} from '@utils/require-route-parent';
import {errorMessage, isNotFoundError, notFoundError} from 'app/grpc';
import {map, of} from 'rxjs';

@Component({
  selector: 'app-twins-group-specifications',
  imports: [],
  templateUrl: './twins-group-specifications.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupSpecifications {
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #attrsClient = inject(AttrsClient);
  readonly #sanitizer = inject(DomSanitizer);

  readonly #groupId = toSignal(
    requireRouteParent(this.#route).paramMap.pipe(map((params) => params.get('group') ?? '')),
    {
      requireSync: true,
    },
  );

  protected readonly groupResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `twins-group-specifications-group-${this.#groupId()}`,
    params: () => this.#groupId(),
    stream: ({params: id}) =>
      id
        ? this.#itemsClient.item(
            new ItemRequest({
              fields: new ItemFields({nameText: true}),
              id,
              language: this.#languageService.language,
            }),
          )
        : notFoundError(),
  });

  protected readonly htmlResource = rxResource({
    id: `twins-group-specifications-html-${this.#groupId()}`,
    params: () => this.#groupId(),
    stream: ({params: id}) =>
      id
        ? this.#attrsClient.getChildSpecifications(
            new GetSpecificationsRequest({itemId: id, language: this.#languageService.language}),
          )
        : of(null),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that; htmlResource's error has no dedicated slot in the template, so it just
  // degrades to null (same as while still loading).
  protected readonly html = computed(() => {
    if (!this.htmlResource.hasValue()) {
      return null;
    }

    const response = this.htmlResource.value();

    // eslint-disable-next-line sonarjs/no-angular-bypass-sanitization -- Preserve the specification table markup rendered by the backend.
    return response ? this.#sanitizer.bypassSecurityTrustHtml(response.html) : null;
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.groupResource.error())) {
        this.#notFound.report();
        return;
      }

      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that, so a non-NOT_FOUND error (surfaced generically by the
      // template instead) doesn't blow up this effect.
      if (!this.groupResource.hasValue()) {
        return;
      }

      const group = this.groupResource.value();
      this.#pageEnv.set({
        pageId: PageId.TWINS_GROUP_SPECIFICATIONS,
        title: $localize`Specifications of ${group.nameText}`,
      });
    });
  }
}
