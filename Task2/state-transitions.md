# Таблица переходов состояний платежа

Состояния:

- **CREATED** — начальное: платёж создан, деньги ещё не списаны.
- **CHECKING** — деньги на транзитном счёте, идут FRAUD_CHECK и COMPLIANCE_CHECK.
- **MANUAL_REVIEW** — ожидание решения оператора по антифроду (до 20 минут).
- **APPROVED** — проверки пройдены, выполняется перевод контрагенту.
- **REFUNDING** — выполняется возврат денег клиенту с транзитного счёта.
- **COMPLETED** — конечное: деньги переведены контрагенту, клиент уведомлён.
- **BLOCKED** — конечное: операция заблокирована проверкой, деньги возвращены, клиент и служба безопасности уведомлены.
- **CANCELLED** — конечное: операция отменена (отказ списания или перевода), клиент уведомлён.

Промежуточные состояния (CHECKING, MANUAL_REVIEW, APPROVED, REFUNDING) — это положение платежа в процессе, их видно в Operate. Payment Service хранит CREATED и конечные статусы.

| **Исходное состояние** | **Переходное состояние** | **Событие** |
| --- | --- | --- |
| CREATED | CHECKING | Деньги списаны на транзитный счёт, запущены FRAUD_CHECK и COMPLIANCE_CHECK |
| CREATED | CANCELLED | Отказ банка при списании (недостаточно средств) |
| CHECKING | APPROVED | Все проверки разрешили транзакцию |
| CHECKING | APPROVED | Истёк cut-off-time, запретов нет |
| CHECKING | MANUAL_REVIEW | FRAUD_CHECK вернул «ручная проверка» |
| CHECKING | REFUNDING | FRAUD_CHECK или COMPLIANCE_CHECK вернул запрет |
| MANUAL_REVIEW | APPROVED | Оператор разрешил, COMPLIANCE_CHECK уже разрешил |
| MANUAL_REVIEW | CHECKING | Оператор разрешил, COMPLIANCE_CHECK ещё не ответил |
| MANUAL_REVIEW | APPROVED | Истекли 20 минут без решения оператора (cut-off), запретов нет |
| MANUAL_REVIEW | REFUNDING | Оператор запретил |
| MANUAL_REVIEW | REFUNDING | COMPLIANCE_CHECK вернул запрет, ручная проверка отменена |
| APPROVED | COMPLETED | Перевод контрагенту подтверждён |
| APPROVED | REFUNDING | Окончательный отказ банка контрагента |
| REFUNDING | BLOCKED | Деньги возвращены клиенту после запрета проверки |
| REFUNDING | CANCELLED | Деньги возвращены клиенту после отказа перевода |
