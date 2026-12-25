import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {environment} from '@environment/environment';
import {MeRequest, UserFields} from '@grpc/spec.pb';
import {UsersClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map} from 'rxjs';

@Component({
  selector: 'app-account-email',
  imports: [ResourceStatus],
  templateUrl: './account-email.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountEmail implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #usersClient = inject(UsersClient);
  protected readonly emailResource = rxResource({
    params: () => this.#auth.account() ?? undefined,
    stream: () =>
      this.#usersClient
        .me(new MeRequest({fields: new UserFields({email: true})}))
        .pipe(map((response) => response.email)),
  });

  protected readonly changeEmailUrl =
    environment.keycloak.url + '/realms/' + environment.keycloak.realm + '/account/#/personal-info';

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.ACCOUNT_EMAIL});
  }
}
