import type {FieldTree} from '@angular/forms/signals';
import type {Item, ItemParent} from '@grpc/models';
import type {ParentChanges} from '@services/item-parents-api';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {UpperCasePipe} from '@angular/common';
import {HttpErrorResponse} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, effect, inject, Injector, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {applyEach, disabled, form, FormField, submit} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemParentType} from '@grpc/models';
import {AuthService, Role} from '@services/auth-service';
import {ContentLanguageService} from '@services/content-language';
import {ItemParentsApi, parentRevisionParams} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {jsonFieldViolations} from '@utils/json-field-violations';
import {maxCodePoints} from '@utils/max-code-points';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {validID} from '@utils/route-param';
import {getItemTypeTranslation} from '@utils/translations';
import {combineLatest, firstValueFrom, map, tap} from 'rxjs';

import {isNotFoundError, notFoundError} from '../../api-error';
import {ToastsService} from '../../toasts/toasts.service';
interface ParentFormValue {
  catname: string;
  itemId: string;
  languages: {language: string; name: string}[];
  parentId: string;
  type: string;
}

interface ParentEditor {
  form: FieldTree<ParentFormValue>;
  item: Item;
  original: ParentFormValue;
  parent: Item;
}

function formValue(row: ItemParent, languages: string[]): ParentFormValue {
  const names = new Map(row.translations.map((entry) => [entry.language, entry.name]));
  return {
    itemId: row.itemId,
    parentId: row.parentId,
    catname: row.catname,
    type: row.type,
    languages: languages.map((language) => ({language, name: names.get(language) ?? ''})),
  };
}

function parentType(value: string): ItemParentType {
  const result = Object.values(ItemParentType).find((type) => type === value);
  if (result === undefined) throw new Error('Invalid parent type');
  return result;
}

function changes(original: ParentFormValue, value: ParentFormValue) {
  const previous: ParentChanges = {};
  const itemParent: ParentChanges = {};
  if (original.type !== value.type) {
    previous.type = parentType(original.type);
    itemParent.type = parentType(value.type);
  }
  if (original.catname !== value.catname) {
    previous.catname = original.catname;
    itemParent.catname = value.catname;
  }
  const names = new Map(original.languages.map((row) => [row.language, row.name]));
  const edited = value.languages.filter((row) => names.get(row.language) !== row.name);
  if (edited.length) {
    previous.translations = edited.map(({language}) => ({language, name: names.get(language) ?? ''}));
    itemParent.translations = edited;
  }
  return Object.keys(itemParent).length ? {itemParent, previous} : null;
}

@Component({
  selector: 'app-moder-item-parent',
  imports: [ResourceStatus, RouterLink, FormField, InvalidParamsPipe, UpperCasePipe],
  templateUrl: './moder-item-parent.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemParent {
  readonly #auth = inject(AuthService);
  readonly #notFound = inject(NotFoundService);
  readonly #injector = inject(Injector);
  readonly #contentLanguage = inject(ContentLanguageService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);

  readonly #routeParams = toSignal(this.#route.paramMap, {requireSync: true});

  protected readonly typeOptions: {name: string; value: ItemParentType}[] = [
    {
      name: $localize`Stock model`,
      value: ItemParentType.ITEM_TYPE_DEFAULT,
    },
    {
      name: $localize`Related`,
      value: ItemParentType.ITEM_TYPE_TUNING,
    },
    {
      name: $localize`Sport`,
      value: ItemParentType.ITEM_TYPE_SPORT,
    },
    {
      name: $localize`Design`,
      value: ItemParentType.ITEM_TYPE_DESIGN,
    },
  ];

  protected readonly canEditRelation = this.#auth.hasRole(Role.CARS_MODER);
  protected readonly errors = signal<InvalidParams>({});
  protected readonly editorResource = rxResource({
    params: () => this.#routeParams(),
    stream: ({params}) => {
      const itemId = params.get('item_id') ?? '';
      const parentId = params.get('parent_id') ?? '';
      if (!validID(itemId) || !validID(parentId) || itemId === parentId) return notFoundError();
      return combineLatest([
        this.#contentLanguage.languages$,
        this.#parentsApi.getItemParent(itemId, parentId, this.#languageService.language),
      ]).pipe(
        map(([languages, row]): ParentEditor => {
          if (!row.item || !row.parent) throw new Error('Missing item in parent relation');
          const original = formValue(row, languages);
          return {
            original,
            item: row.item,
            parent: row.parent,
            form: form(
              signal(original),
              (path) => {
                maxCodePoints(path.catname, 150);
                applyEach(path.languages, (language) => {
                  maxCodePoints(language.name, 255);
                });
                disabled(path, {when: ({state}) => state.submitting()});
                disabled(path.type, {when: () => !this.canEditRelation()});
                disabled(path.catname, {when: () => !this.canEditRelation()});
              },
              {injector: this.#injector},
            ),
          };
        }),
        tap(({item}) => {
          this.errors.set({});
          this.#pageEnv.set({
            layout: {isAdminPage: true},
            pageId: PageId.MODER_ITEM_PARENT,
            title: getItemTypeTranslation(item.itemTypeId, 'name') + ': ' + item.nameText,
          });
        }),
      );
    },
  });
  protected readonly editor = computed(() =>
    this.editorResource.hasValue() ? this.editorResource.value() : undefined,
  );
  protected readonly item = computed(() => this.editor()?.item);
  protected readonly parent = computed(() => this.editor()?.parent);

  constructor() {
    effect(() => {
      if (isNotFoundError(this.editorResource.error())) this.#notFound.report();
    });
  }

  protected save(editor: ParentEditor): void {
    void submit(editor.form, async () => {
      this.errors.set({});
      try {
        const request = changes(editor.original, editor.form().value());
        if (!request) return;
        const params = await parentRevisionParams(request.previous);
        if (this.editor() !== editor) return;
        const result = await firstValueFrom(
          this.#parentsApi.updateItemParent(
            editor.original.itemId,
            editor.original.parentId,
            request.itemParent,
            params,
          ),
        );
        if (this.editor() !== editor) return;
        editor.original = formValue(
          result,
          editor.original.languages.map((row) => row.language),
        );
        editor.form().reset(editor.original);
      } catch (error: unknown) {
        if (this.editor() !== editor) return;
        if (isNotFoundError(error)) {
          this.#notFound.report();
          return;
        }
        const issues = error instanceof HttpErrorResponse ? jsonFieldViolations(error.error) : {};
        this.errors.set(issues);
        const fields = Object.keys(issues);
        if (!fields.length || fields.some((field) => field !== 'catname' && !field.startsWith('translations.')))
          this.#toastService.handleError(error);
      }
    });
  }
}
