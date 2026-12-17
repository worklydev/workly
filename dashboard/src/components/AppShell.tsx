import { Outlet } from 'react-router';
import { useSlots } from '../context';
import { Header } from './Header';
import { KeyboardNav } from './KeyboardNav';
import { Sidebar } from './Sidebar';

export function AppShell() {
  const { banner } = useSlots();
  return (
    <div className="flex h-screen bg-background text-foreground">
      <Sidebar />
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-surface sm:my-2 sm:mr-2 sm:rounded-xl sm:border sm:border-border">
        <Header />
        <main className="flex-1 overflow-auto p-4 sm:p-6">
          <div className="mx-auto flex max-w-6xl flex-col gap-8">
            {banner}
            <Outlet />
          </div>
        </main>
      </div>
      <KeyboardNav />
    </div>
  );
}
