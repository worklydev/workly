import { useState } from 'react';
import { KeyRound } from 'lucide-react';
import { Button } from '../primitives/button';
import { Input } from '../primitives/input';
import { AutumnRidge } from '../primitives/texture';
import { API_KEY_STORAGE, storedKey } from '../lib/apiKey';
import { Logo } from './Logo';

export function ApiKeyPrompt({ retry }: { retry: () => void }) {
  const [key, setKey] = useState('');
  const hadKey = storedKey() !== undefined;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    localStorage.setItem(API_KEY_STORAGE, key.trim());
    retry();
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-4 sm:p-6">
      <div className="relative w-full max-w-sm overflow-hidden rounded-xl border border-border bg-surface">
        <AutumnRidge
          direction="horizontal"
          mask="fade-bottom"
          className="absolute inset-x-0 top-0 h-28 opacity-22 dark:opacity-28"
        />
        <form onSubmit={submit} className="relative flex flex-col gap-5 p-6 pt-7">
          <div className="flex flex-col gap-3">
            <Logo className="size-7" />
            <div className="flex flex-col gap-1">
              <h1 className="text-xl">API key required</h1>
              <p className="text-sm text-muted-foreground">
                {hadKey
                  ? 'The saved key was rejected. Enter the current one.'
                  : 'This server requires an API key (WORKLY_API_KEY). It is kept in this browser only.'}
              </p>
            </div>
          </div>
          <div className="flex flex-col gap-3">
            <Input
              icon={<KeyRound />}
              type="password"
              autoFocus
              placeholder="API key"
              value={key}
              onChange={(e) => setKey(e.target.value)}
            />
            <Button type="submit" variant="default" size="lg" disabled={!key.trim()}>
              Continue
            </Button>
          </div>
        </form>
      </div>
    </div>
  );
}
