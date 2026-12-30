import type {Item, PictureItemType} from '@grpc/models';
import type {NgbTypeaheadSelectItemEvent} from '@ng-bootstrap/ng-bootstrap';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, inject, input, output, signal} from '@angular/core';
import {form, FormField} from '@angular/forms/signals';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType, PictureItemListOptions} from '@grpc/models';
import {NgbTypeahead} from '@ng-bootstrap/ng-bootstrap';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, distinctUntilChanged, map, of, startWith, switchMap, timer} from 'rxjs';

export interface PersonSearchSelection {
  id: string;
  nameHtml: string;
  nameText: string;
}

@Component({
  selector: 'app-person-search',
  imports: [FormField, NgbTypeahead],
  templateUrl: './person-search.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonSearch {
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);

  /** When set, only persons already linked to at least one picture with this picture-item type
   * are offered (e.g. PICTURE_ITEM_AUTHOR → the catalogue's known photo authors). */
  readonly pictureItemType = input<null | PictureItemType>(null);
  readonly placeholder = input<string>('');

  readonly selected = output<PersonSearchSelection>();

  protected readonly query = form(signal(''));

  protected readonly dataSource: (text$: Observable<string>) => Observable<Item[]> = (text$) =>
    text$.pipe(
      map((query) => query.trim()),
      distinctUntilChanged(),
      switchMap((trimmed) => {
        if (trimmed === '') {
          return of<Item[]>([]);
        }

        const options = ItemListOptions.create({
          name: '%' + trimmed.replaceAll(/[\\%_]/gu, String.raw`\$&`) + '%',
          typeId: ItemType.ITEM_TYPE_PERSON,
        });

        const pictureItemType = this.pictureItemType();
        if (pictureItemType !== null) {
          options.pictureItems = PictureItemListOptions.create({typeId: pictureItemType});
        }

        return timer(200).pipe(
          switchMap(() =>
            this.#itemsApi.list(
              ItemsRequest.create({
                fields: ItemFields.create({nameHtml: true, nameText: true}),
                language: this.#languageService.language,
                limit: 10,
                options,
                skipPaginator: true,
              }),
            ),
          ),
          map((response) => response.items),
          catchError((err: unknown) => {
            this.#toastService.handleError(err);
            return of<Item[]>([]);
          }),
          startWith([] as Item[]),
        );
      }),
    );

  protected readonly formatter = (x: Item | string): string => (typeof x === 'string' ? x : x.nameText);

  protected onSelect(event: NgbTypeaheadSelectItemEvent): void {
    // ng-bootstrap types the event item as `any`; dataSource is the only feed and resolves Item[].
    const item = event.item as Item;
    this.selected.emit({id: item.id, nameHtml: item.nameHtml, nameText: item.nameText});
    this.query().value.set('');
    event.preventDefault();
  }

  public clear(): void {
    this.query().value.set('');
  }
}
