import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {getAttrsTranslation} from '@utils/translations';

import type {AttrAttributeTreeItem} from '../../../../api/attrs/attrs.service';

@Component({
  selector: 'app-moder-attrs-zone-attribute-list',
  standalone: true,
  templateUrl: './moder-attrs-zone-attribute-list.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerAttrsZoneAttributeList {
  readonly attributes = input.required<AttrAttributeTreeItem[]>();
  readonly positions = input.required<ReadonlyMap<string, number>>();

  protected readonly orderedAttributes = computed(() => {
    const positions = this.positions();
    return [...this.attributes()].sort(
      (a, b) => (positions.get(a.id) ?? Number.MAX_SAFE_INTEGER) - (positions.get(b.id) ?? Number.MAX_SAFE_INTEGER),
    );
  });

  protected getAttrsTranslation(id: string): string {
    return getAttrsTranslation(id);
  }
}
