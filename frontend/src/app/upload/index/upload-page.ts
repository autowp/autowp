import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {AuthService} from '@services/auth-service';

import {UploadIndex} from './upload-index';

@Component({
  selector: 'app-upload-page',
  imports: [UploadIndex],
  template: '@for (key of [batchKey()]; track key) { <app-upload-index /> }',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadPage {
  readonly #auth = inject(AuthService);
  readonly #params = toSignal(inject(ActivatedRoute).queryParamMap, {requireSync: true});
  protected readonly batchKey = computed(() =>
    JSON.stringify([
      this.#auth.account(),
      ...['item_id', 'replace', 'perspective_id'].map((key) => this.#params().getAll(key)),
    ]),
  );
}
