'use server';

export async function submitServerEcho(prevState: string, formData: FormData): Promise<string> {
  const raw = formData.get('message');
  const text = typeof raw === 'string' ? raw.trim() : '';
  if (!text) {
    return 'empty';
  }
  return `echo:${text}`;
}
