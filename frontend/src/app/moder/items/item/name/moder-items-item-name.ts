import type {FieldTree} from '@angular/forms/signals';
import type {Item} from '@grpc/spec.pb';

import {UpperCasePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, Injector, input, output, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {applyEach, disabled, form, FormField, submit} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {GetItemLanguagesRequest, ItemLanguage, SaveItemLanguagesRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NgbNav, NgbNavContent, NgbNavItem, NgbNavLink, NgbNavLinkBase, NgbNavOutlet} from '@ng-bootstrap/ng-bootstrap';
import {ContentLanguageService} from '@services/content-language';
import {maxCodePoints} from '@utils/max-code-points';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {combineLatest, firstValueFrom, map, of} from 'rxjs';

import {MarkdownEdit} from '../../../../markdown-edit/markdown-edit/markdown-edit';
import {ToastsService} from '../../../../toasts/toasts.service';
interface LanguagesFormValue {
  languages: Pick<ItemLanguage, 'fullText' | 'fullTextId' | 'itemId' | 'language' | 'name' | 'text' | 'textId'>[];
}

@Component({
  selector: 'app-moder-items-item-name',
  imports: [
    ResourceStatus,
    NgbNav,
    NgbNavItem,
    NgbNavLink,
    NgbNavLinkBase,
    NgbNavContent,
    FormField,
    MarkdownEdit,
    RouterLink,
    NgbNavOutlet,
    UpperCasePipe,
  ],
  templateUrl: './moder-items-item-name.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemName {
  readonly #injector = inject(Injector);
  readonly #toasts = inject(ToastsService);
  readonly #contentLanguage = inject(ContentLanguageService);
  readonly #itemsClient = inject(ItemsClient);

  readonly saved = output<number>();
  readonly item = input.required<Item>();

  protected readonly languages$ = this.#contentLanguage.languages$.pipe(
    map((contentLanguages) => {
      const languages = new Map<string, ItemLanguage>();

      for (const language of contentLanguages) {
        languages.set(
          language,
          new ItemLanguage({
            fullText: '',
            fullTextId: 0,
            language,
            name: '',
            text: '',
            textId: 0,
          }),
        );
      }

      return languages;
    }),
  );

  protected readonly editFormResource = rxResource({
    params: () => this.item().id,
    stream: ({params: id}) =>
      combineLatest([
        of(id),
        this.#itemsClient.getItemLanguages(new GetItemLanguagesRequest({itemId: id})),
        this.languages$,
      ]).pipe(
        map(([itemId, {items}, languages]) => {
          languages.forEach((language) => {
            language.itemId = itemId;
          });

          for (const value of items ?? []) {
            languages.set(value.language, value);
          }

          const original = Array.from(languages.values()).map(
            ({itemId, language, name, text, textId, fullText, fullTextId}) => ({
              itemId,
              language,
              name,
              text,
              textId,
              fullText,
              fullTextId,
            }),
          );
          const editForm = form(
            signal<LanguagesFormValue>({languages: original}),
            (path) => {
              applyEach(path.languages, (language) => {
                maxCodePoints(language.name, 255);
              });
              disabled(path, {when: ({state}) => state.submitting()});
            },
            {injector: this.#injector},
          );
          return {editForm, original, itemId};
        }),
      ),
  });

  protected saveLanguages(editForm: FieldTree<LanguagesFormValue>): void {
    void submit(editForm, async () => {
      const value = editForm().value();

      if (!this.editFormResource.hasValue()) return;
      const data = this.editFormResource.value();
      if (data.editForm !== editForm) return;
      const changes: SaveItemLanguagesRequest.Change[] = [];
      for (const [index, row] of value.languages.entries()) {
        const previous = data.original[index];
        if (
          !previous ||
          (row.name === previous.name && row.text === previous.text && row.fullText === previous.fullText)
        )
          continue;
        changes.push(
          new SaveItemLanguagesRequest.Change({previous: new ItemLanguage(previous), value: new ItemLanguage(row)}),
        );
      }
      if (!changes.length) return;
      try {
        const result = await firstValueFrom(
          this.#itemsClient.saveItemLanguages(new SaveItemLanguagesRequest({itemId: data.itemId, changes})),
        );
        if (!this.editFormResource.hasValue() || this.editFormResource.value() !== data) return;
        const rows = new Map((result.items ?? []).map((row) => [row.language, row]));
        data.original = data.original.map(({itemId, language}) => {
          const row = rows.get(language);
          return {
            itemId,
            language,
            name: row?.name ?? '',
            text: row?.text ?? '',
            fullText: row?.fullText ?? '',
            textId: row?.textId ?? 0,
            fullTextId: row?.fullTextId ?? 0,
          };
        });
        editForm().reset({languages: data.original});
        this.saved.emit(rows.size);
      } catch (error: unknown) {
        this.#toasts.handleError(error);
      }
    });
  }
}
