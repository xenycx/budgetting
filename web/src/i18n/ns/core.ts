import { defineNs } from '../define'

export const core = defineNs(
  {
    app: { name: 'ბიუჯეტი', loading: 'იტვირთება…', language: 'ენა' },
    common: {
      save: 'შენახვა',
      cancel: 'გაუქმება',
      confirm: 'დადასტურება',
      undo: 'დაბრუნება',
      close: 'დახურვა',
      error: 'რაღაც შეცდომა მოხდა',
      retry: 'ხელახლა ცდა',
      signOut: 'გასვლა',
    },
  },
  {
    app: { name: 'Budgetting', loading: 'Loading…', language: 'Language' },
    common: {
      save: 'Save',
      cancel: 'Cancel',
      confirm: 'Confirm',
      undo: 'Undo',
      close: 'Close',
      error: 'Something went wrong',
      retry: 'Try again',
      signOut: 'Sign out',
    },
  },
)
