import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {AuthService} from '@services/auth-service';

import {UploadIndex} from './upload-index';

@Component({
  selector: 'app-upload-page',
  imports: [UploadIndex],
  template: '@for (account of [auth.account()]; track account) { <app-upload-index /> }',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadPage {
  protected readonly auth = inject(AuthService);
}
