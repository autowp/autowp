import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {Router, RouterOutlet} from '@angular/router';
import {AuthService, Role} from '@services/auth-service';

// Route guards run on navigation. Destroy the active page, including its
// resources and drafts, when the session changes without a navigation.
@Component({
  selector: 'app-moder-session',
  imports: [RouterOutlet],
  template: '@if (active()) { <router-outlet /> }',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerSession {
  readonly #auth = inject(AuthService);
  readonly #router = inject(Router);
  readonly #moder = this.#auth.hasRole(Role.MODER);
  readonly #account = this.#auth.account();
  protected readonly active = computed(
    () => !!this.#account && this.#auth.account() === this.#account && this.#moder(),
  );
  constructor() {
    effect(() => {
      if (!this.active()) void this.#router.navigateByUrl(this.#moder() ? '/' : '/error-403', {replaceUrl: true});
    });
  }
}
