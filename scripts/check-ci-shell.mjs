import {execFileSync, spawnSync} from 'node:child_process';

// Resolve YAML aliases without expanding CI variables or executing any job commands.
const pipeline = JSON.parse(execFileSync('yq', ['-o=json', 'explode(.)', '.gitlab-ci.yml'], {encoding: 'utf8'}));
let checked = 0;
for (const [name, job] of Object.entries(pipeline)) {
  if (!job?.script) continue;
  // GitLab runs after_script in a separate shell.
  for (const [phase, commands] of [
    ['script', [job.before_script ?? [], job.script]],
    ['after_script', [job.after_script ?? []]],
  ]) {
    const lines = commands.flat(Infinity);
    if (!lines.length) continue;
    const result = spawnSync('shellcheck', ['-s', 'bash', '-'], {encoding: 'utf8', input: lines.join('\n') + '\n'});
    if (result.error) throw result.error;
    if (result.status !== 0) {
      console.error(`${name}.${phase}\n${result.stdout}${result.stderr}`);
      process.exitCode = 1;
    }
    checked++;
  }
}
if (!checked) throw new Error('No GitLab CI shell commands found');
console.log(`ShellCheck checked ${checked} GitLab CI scripts`);
