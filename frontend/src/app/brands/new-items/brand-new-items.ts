import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {NewItemsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';

@Component({
  selector: 'app-brand-new-items',
  imports: [ResourceStatus],
  templateUrl: './brand-new-items.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrandNewItems {
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly brandId = input.required<string>();

  protected readonly responseResource = rxResource({
    params: () => this.brandId(),
    stream: ({params}) =>
      this.#itemsClient.getBrandNewItems(
        new NewItemsRequest({itemId: params, language: this.#languageService.language}),
      ),
  });
}
