import { defineNs } from '../define'

// Namespace "insights" — /insights: charts across months, places, days and goals.
export const insights = defineNs(
  {
    title: 'ანალიზი',
    monthLabel: 'თვე',
    prevMonth: 'წინა თვე',
    nextMonth: 'შემდეგი თვე',
    range: 'პერიოდი',
    months: (n: number) => `${n} თვე`,
    loadFailed: 'ანალიზი ვერ ჩაიტვირთა',
    emptyTitle: 'ჯერ ხარჯი არ გაქვთ',
    emptyBody: 'დაამატეთ რამდენიმე ხარჯი და აქ გამოჩნდება, სად და როდის ხარჯავთ.',
    add: 'ხარჯის დამატება',
    hints: {
      compare: 'რამდენი დახარჯეთ წინა თვის იმავე დღეებთან შედარებით.',
      categories: 'სვეტი = ერთი თვე, ფერი = კატეგორია.',
      calendar: 'რაც უფრო მუქია დღე, მით მეტი დახარჯეთ.',
      merchants: 'მაღაზია ან ადგილი, რომელიც ხარჯის ჩაწერისას მიუთითეთ.',
      goals: 'რამდენი იყო დაგროვილი თითოეული თვის ბოლოს. წყვეტილი ხაზი — მიზანი.',
    },
    noGoals: 'დაგროვების მიზანი ჯერ არ გაქვთ. დაამატეთ ბიუჯეტის გვერდზე.',
    toBudgets: 'ბიუჯეტზე გადასვლა',
  },
  {
    title: 'Insights',
    monthLabel: 'Month',
    prevMonth: 'Previous month',
    nextMonth: 'Next month',
    range: 'Period',
    months: (n: number) => `${n} months`,
    loadFailed: 'Couldn’t load insights',
    emptyTitle: 'No spending yet',
    emptyBody: 'Add a few expenses and you’ll see where and when you spend.',
    add: 'Add expense',
    hints: {
      compare: 'How much you spent compared with the same days last month.',
      categories: 'Each bar is a month, each colour a category.',
      calendar: 'The darker the day, the more you spent.',
      merchants: 'The shop or place you entered with each expense.',
      goals: 'How much was saved at the end of each month. Dashed line = the goal.',
    },
    noGoals: 'You have no savings goals yet. Add one on the Budgets page.',
    toBudgets: 'Go to Budgets',
  },
)
